package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// providerParams returns map with Provider key for i18n templates
func providerParams(name string) map[string]any {
	return map[string]any{"Provider": name}
}

// GenerateOAuthCode generates a state code for OAuth CSRF protection
func GenerateOAuthCode(c *gin.Context) {
	session := sessions.Default(c)
	state := common.GetRandomString(12)
	affCode := c.Query("aff")
	// aff 来自未认证的查询参数，会写进 session cookie。超长值会让
	// securecookie 拒绝保存整个会话（cookie 上限 4096 字节），把 state
	// 一起带崩，访客从此无法发起任何 OAuth 登录。正常邀请码远短于此；
	// 超过 2KB 的输入视为滥用直接拒绝，4096 以内的余量留给 state 与
	// 其他会话字段。
	if len(affCode) > 2048 {
		affCode = ""
	}
	if affCode != "" {
		session.Set("aff", affCode)
	}
	session.Set("oauth_state", state)
	err := session.Save()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    state,
	})
}

// HandleOAuth handles OAuth callback for all standard OAuth providers
func HandleOAuth(c *gin.Context) {
	providerName := c.Param("provider")
	provider := oauth.GetProvider(providerName)
	if provider == nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgOAuthUnknownProvider),
		})
		return
	}

	session := sessions.Default(c)

	// 1. Validate state (CSRF protection)
	state := c.Query("state")
	desktopRequest, hasDesktopRequest, err := getDesktopOAuthRequestByState(state)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if state == "" || (!hasDesktopRequest && (session.Get("oauth_state") == nil || state != session.Get("oauth_state").(string))) {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgOAuthStateInvalid),
		})
		return
	}

	// 2. Check if user is already logged in (bind flow)
	username := session.Get("username")
	if hasDesktopRequest {
		if desktopRequest.Mode == desktopOAuthModeBind {
			handleDesktopOAuthBind(c, provider, desktopRequest)
			return
		}
	} else if username != nil {
		handleOAuthBind(c, provider)
		return
	}

	// 3. Check if provider is enabled
	if !provider.IsEnabled() {
		common.ApiErrorI18n(c, i18n.MsgOAuthNotEnabled, providerParams(provider.GetName()))
		return
	}

	// 4. Handle error from provider
	errorCode := c.Query("error")
	if errorCode != "" {
		errorDescription := c.Query("error_description")
		if hasDesktopRequest {
			// 这个分支不要求换码：任何拿到 state 的人都能用任意
			// error_description 把待确认的请求置为失败。失败提示只存固定
			// 文案，否则桌面端 poll 与确认页会原样显示攻击者选定的内容
			// （文案反射，可用于社工）；原始值只写服务端日志。
			common.SysLog(fmt.Sprintf("desktop oauth callback error: provider=%s code=%s description_present=%t",
				provider.GetName(), errorCode, errorDescription != ""))
			if err := failDesktopOAuthRequest(state, desktopOAuthProviderErrorMessage); err != nil {
				common.ApiError(c, err)
				return
			}
		}
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": errorDescription,
		})
		return
	}

	// 5. Exchange code for token
	code := c.Query("code")
	token, err := provider.ExchangeToken(c.Request.Context(), code, c)
	if err != nil {
		if hasDesktopRequest {
			if storeErr := failDesktopOAuthRequest(state, desktopOAuthFailureMessage(c, err)); storeErr != nil {
				common.ApiError(c, storeErr)
				return
			}
		}
		handleOAuthError(c, err)
		return
	}

	// 6. Get user info
	oauthUser, err := provider.GetUserInfo(c.Request.Context(), token)
	if err != nil {
		if hasDesktopRequest {
			if storeErr := failDesktopOAuthRequest(state, desktopOAuthFailureMessage(c, err)); storeErr != nil {
				common.ApiError(c, storeErr)
				return
			}
		}
		handleOAuthError(c, err)
		return
	}

	// 7. Find or create user
	options := oauthFindOrCreateOptions{
		AllowAutoRegister:     true,
		AllowAutoMergeByEmail: false,
		InitialRole:           common.RoleCommonUser,
		AffiliateCode:         desktopRequestAffiliateCode(desktopRequest, hasDesktopRequest),
	}
	if genericProvider, ok := provider.(*oauth.GenericOAuthProvider); ok {
		if config := genericProvider.GetConfig(); config != nil {
			options.AllowAutoMergeByEmail = config.AutoMergeByEmail
		}
	}
	resolvedUser, err := findOrCreateOAuthUserWithOptions(c, provider, oauthUser, session, options)
	if err != nil {
		if hasDesktopRequest {
			if storeErr := failDesktopOAuthRequest(state, desktopOAuthFailureMessage(c, err)); storeErr != nil {
				common.ApiError(c, storeErr)
				return
			}
		}
		handleOAuthUserError(c, err)
		return
	}

	// 8. Check user status
	if resolvedUser.User.Status != common.UserStatusEnabled {
		if hasDesktopRequest {
			if storeErr := failDesktopOAuthRequest(state, i18n.T(c, i18n.MsgOAuthUserBanned)); storeErr != nil {
				common.ApiError(c, storeErr)
				return
			}
		}
		common.ApiErrorI18n(c, i18n.MsgOAuthUserBanned)
		return
	}
	if resolvedUser.BindAfterStatusCheck {
		if err := bindOAuthIdentityToUser(resolvedUser.User, provider, oauthUser.ProviderUserID); err != nil {
			if hasDesktopRequest {
				if storeErr := failDesktopOAuthRequest(state, desktopOAuthFailureMessage(c, err)); storeErr != nil {
					common.ApiError(c, storeErr)
					return
				}
			}
			common.ApiError(c, err)
			return
		}
	}

	if hasDesktopRequest {
		// 桌面端 login 的回调跑在系统浏览器里，桌面应用自己的会话由 poll 在
		// 桌面 webview 内签发。回调本身不能完成 handoff，也不能给系统浏览器
		// setupLogin：
		//
		//   - state 只与状态存储比对，不绑定任何浏览器会话。若回调一到达就
		//     完成 handoff，第三方页面把带自己 state 的授权链接送进受害者
		//     浏览器，就能让那台浏览器把受害者账号交给发起轮询的攻击者。
		//   - 因此这里只登记"待确认"，并把一次性浏览器令牌写进当前响应；
		//     必须在这台浏览器里输入桌面端显示的确认码，handoff 才完成。
		//   - 二次验证门控也在 setupLoginWithResult 内，跳过它不会削弱 2FA：
		//     poll 走的是同一收口，桌面端仍会收到 require_2fa。
		if desktopRequest.ConfirmCode == "" {
			message := "该桌面端登录请求缺少确认码，请重新发起登录"
			if storeErr := failDesktopOAuthRequest(state, message); storeErr != nil {
				common.ApiError(c, storeErr)
				return
			}
			respondDesktopOAuthCallbackFailure(c, message)
			return
		}
		if err := stageDesktopOAuthConfirmation(c, state, resolvedUser.User.Id, oauthUser.ProviderUserID); err != nil {
			common.ApiError(c, err)
			return
		}
		respondDesktopOAuthAwaitingConfirmation(c, state, desktopOAuthModeLogin)
		return
	}

	// 9. Setup login
	setupLogin(resolvedUser.User, c)
}

func desktopRequestAffiliateCode(request *desktopOAuthRequest, hasRequest bool) string {
	if !hasRequest || request == nil {
		return ""
	}
	return request.AffCode
}

// handleOAuthBind handles binding OAuth account to existing user
func handleOAuthBind(c *gin.Context, provider oauth.Provider) {
	if !provider.IsEnabled() {
		common.ApiErrorI18n(c, i18n.MsgOAuthNotEnabled, providerParams(provider.GetName()))
		return
	}

	// Exchange code for token
	code := c.Query("code")
	token, err := provider.ExchangeToken(c.Request.Context(), code, c)
	if err != nil {
		handleOAuthError(c, err)
		return
	}

	// Get user info
	oauthUser, err := provider.GetUserInfo(c.Request.Context(), token)
	if err != nil {
		handleOAuthError(c, err)
		return
	}

	handleOAuthBindWithUser(c, provider, oauthUser)
}

func handleOAuthBindWithUser(c *gin.Context, provider oauth.Provider, oauthUser *oauth.OAuthUser) {
	err := bindOAuthIdentityToCurrentUser(c, provider, oauthUser)
	if err != nil {
		if boundErr, ok := err.(*OAuthAlreadyBoundError); ok {
			common.ApiErrorI18n(c, i18n.MsgOAuthAlreadyBound, providerParams(boundErr.Provider))
			return
		}
		if errors.Is(err, common.ErrKeyLockTimeout) {
			common.ApiErrorMsg(c, "该身份正在完成登录或绑定，请稍后重试")
			return
		}
		common.ApiError(c, err)
		return
	}
	// 绑定成功即消费一次性 state，与 github/discord/oidc/linuxdo 各自的绑定
	// 路径保持一致。否则统一路径下 state 会随 30 天会话长期有效：观察到
	// 一次回调 URL 的人可重放它，把自己的 IdP 身份绑到受害者账户。
	consumeOAuthState(c)

	common.ApiSuccessI18n(c, i18n.MsgOAuthBindSuccess, gin.H{
		"action": "bind",
	})
}

func handleDesktopOAuthBind(c *gin.Context, provider oauth.Provider, request *desktopOAuthRequest) {
	if !provider.IsEnabled() {
		if err := failDesktopOAuthRequest(request.State, i18n.T(c, i18n.MsgOAuthNotEnabled, providerParams(provider.GetName()))); err != nil {
			common.ApiError(c, err)
			return
		}
		common.ApiErrorI18n(c, i18n.MsgOAuthNotEnabled, providerParams(provider.GetName()))
		return
	}

	code := c.Query("code")
	token, err := provider.ExchangeToken(c.Request.Context(), code, c)
	if err != nil {
		if storeErr := failDesktopOAuthRequest(request.State, desktopOAuthFailureMessage(c, err)); storeErr != nil {
			common.ApiError(c, storeErr)
			return
		}
		handleOAuthError(c, err)
		return
	}

	oauthUser, err := provider.GetUserInfo(c.Request.Context(), token)
	if err != nil {
		if storeErr := failDesktopOAuthRequest(request.State, desktopOAuthFailureMessage(c, err)); storeErr != nil {
			common.ApiError(c, storeErr)
			return
		}
		handleOAuthError(c, err)
		return
	}

	user := model.User{Id: request.BindUserID}
	if err := user.FillUserById(); err != nil {
		if storeErr := failDesktopOAuthRequest(request.State, desktopOAuthFailureMessage(c, err)); storeErr != nil {
			common.ApiError(c, storeErr)
			return
		}
		common.ApiError(c, err)
		return
	}
	if user.Status != common.UserStatusEnabled {
		if err := failDesktopOAuthRequest(request.State, i18n.T(c, i18n.MsgOAuthUserBanned)); err != nil {
			common.ApiError(c, err)
			return
		}
		common.ApiErrorI18n(c, i18n.MsgOAuthUserBanned)
		return
	}
	// 发起绑定只校验了当时的会话世代；回调发生在 10 分钟 TTL 内，这段时间里
	// 用户可能已经改密。改密前的会话签发的请求不能把第三方账号绑进账户。
	if err := ensureDesktopBindSessionStillCurrent(request, &user); err != nil {
		if storeErr := failDesktopOAuthRequest(request.State, err.Error()); storeErr != nil {
			common.ApiError(c, storeErr)
			return
		}
		common.ApiError(c, err)
		return
	}
	if err := ensureProviderBindingAvailableForUser(&user, provider, oauthUser); err != nil {
		if storeErr := failDesktopOAuthRequest(request.State, desktopOAuthFailureMessage(c, err)); storeErr != nil {
			common.ApiError(c, storeErr)
			return
		}
		if boundErr, ok := err.(*OAuthAlreadyBoundError); ok {
			common.ApiErrorI18n(c, i18n.MsgOAuthAlreadyBound, providerParams(boundErr.Provider))
			return
		}
		common.ApiError(c, err)
		return
	}

	// 真正的绑定推迟到浏览器确认之后：回调跑在系统浏览器里，若在这里直接
	// bindOAuthIdentityToUser，把授权链接送进受害者浏览器的人无需任何确认，
	// 就能把受害者的第三方身份挂到自己账户上。
	if request.ConfirmCode == "" {
		message := "该桌面端绑定请求缺少确认码，请重新发起操作"
		if storeErr := failDesktopOAuthRequest(request.State, message); storeErr != nil {
			common.ApiError(c, storeErr)
			return
		}
		respondDesktopOAuthCallbackFailure(c, message)
		return
	}
	if err := stageDesktopOAuthConfirmation(c, request.State, user.Id, oauthUser.ProviderUserID); err != nil {
		common.ApiError(c, err)
		return
	}
	respondDesktopOAuthAwaitingConfirmation(c, request.State, desktopOAuthModeBind)
}

func bindOAuthIdentityToCurrentUser(c *gin.Context, provider oauth.Provider, oauthUser *oauth.OAuthUser) error {
	lockKeys := oauthIdentityLockKeys(provider, oauthUser.ProviderUserID)
	if len(lockKeys) == 0 {
		return bindOAuthIdentityToCurrentUserLocked(c, provider, oauthUser)
	}
	return common.WithKeyLocks(c.Request.Context(), lockKeys, registerIdentityLockTimeout, registerIdentityLockTTL, func() error {
		return bindOAuthIdentityToCurrentUserLocked(c, provider, oauthUser)
	})
}

func bindOAuthIdentityToCurrentUserLocked(c *gin.Context, provider oauth.Provider, oauthUser *oauth.OAuthUser) error {
	// 绑定是公开回调：必须复读用户状态，被禁用账号的旧会话不得再绑定新身份。
	user, err := resolveEnabledBindUser(c)
	if err != nil {
		return err
	}

	if err := ensureProviderBindingAvailableForUser(user, provider, oauthUser); err != nil {
		return err
	}

	// Handle binding based on provider type
	if customBindingProvider, ok := provider.(oauth.CustomBindingProvider); ok {
		// Custom provider: use user_oauth_bindings table
		err = model.UpdateUserOAuthBinding(user.Id, customBindingProvider.GetProviderId(), oauthUser.ProviderUserID)
		if err != nil {
			return err
		}
	} else {
		// Built-in provider: update user record directly
		if err := ensureBuiltInProviderBindingAvailable(user, provider, oauthUser); err != nil {
			return err
		}
		provider.SetProviderUserID(user, oauthUser.ProviderUserID)
		err = user.Update(false)
		if err != nil {
			return err
		}
	}
	return nil
}

// findOrCreateOAuthUser finds existing user or creates new user
func findOrCreateOAuthUser(c *gin.Context, provider oauth.Provider, oauthUser *oauth.OAuthUser, session sessions.Session) (*oauthUserResolutionResult, error) {
	return findOrCreateOAuthUserWithOptions(c, provider, oauthUser, session, oauthFindOrCreateOptions{
		AllowAutoRegister:     true,
		AllowAutoMergeByEmail: false,
		InitialRole:           common.RoleCommonUser,
	})
}

type oauthFindOrCreateOptions struct {
	AllowAutoRegister     bool
	AllowAutoMergeByEmail bool
	InitialRole           int
	InitialGroup          string
	AffiliateCode         string
}

type oauthUserResolutionResult struct {
	User                  *model.User
	BindAfterStatusCheck  bool
	AutoRegisterTriggered bool
	EmailMergeTriggered   bool
}

var errOAuthIdentityAlreadyTaken = errors.New("该第三方账号已被绑定")

// oauthIdentityLockKeys 返回内置 OAuth 身份认领的键锁 key。github_id 等
// 身份列只有普通索引：两个并发回调都以「未占用」开始、都以写入结束，同
// 一个外部身份就会落进两个账户，之后按身份 First 查询任意选边，等于登录
// 错绑与接管面。custom 提供商由 user_oauth_bindings 的
// (provider_id, provider_user_id) 唯一索引兜底，不叠加应用层锁。键锁与
// 密码注册同一机制：Redis 下跨实例生效，无 Redis 退回进程内互斥。
func oauthIdentityLockKeys(provider oauth.Provider, providerUserID string) []string {
	return oauthIdentityLockKeysForSlug(oauthIdentitySlug(provider), providerUserID)
}

func oauthIdentityLockKeysForSlug(slug string, providerUserID string) []string {
	providerUserID = strings.TrimSpace(providerUserID)
	if slug == "" || providerUserID == "" {
		return nil
	}
	return []string{"oauth:identity:" + slug + ":" + providerUserID}
}

// oauthIdentitySlug 为内置提供商给出固定命名空间；没有专属命名的按前缀
// 归一。custom 提供商返回空串，交给绑定表的数据库唯一索引。
func oauthIdentitySlug(provider oauth.Provider) string {
	switch provider.(type) {
	case *oauth.GitHubProvider:
		return "github"
	case *oauth.DiscordProvider:
		return "discord"
	case *oauth.OIDCProvider:
		return "oidc"
	case *oauth.LinuxDOProvider:
		return "linuxdo"
	}
	if _, ok := provider.(oauth.CustomBindingProvider); ok {
		return ""
	}
	return strings.TrimSuffix(provider.GetProviderPrefix(), "_")
}

func findOrCreateOAuthUserWithOptions(c *gin.Context, provider oauth.Provider, oauthUser *oauth.OAuthUser, session sessions.Session, options oauthFindOrCreateOptions) (*oauthUserResolutionResult, error) {
	lockKeys := oauthIdentityLockKeys(provider, oauthUser.ProviderUserID)
	if len(lockKeys) == 0 {
		return findOrCreateOAuthUserLocked(c, provider, oauthUser, session, options)
	}
	var result *oauthUserResolutionResult
	err := common.WithKeyLocks(c.Request.Context(), lockKeys, registerIdentityLockTimeout, registerIdentityLockTTL, func() error {
		var innerErr error
		result, innerErr = findOrCreateOAuthUserLocked(c, provider, oauthUser, session, options)
		return innerErr
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func findOrCreateOAuthUserLocked(c *gin.Context, provider oauth.Provider, oauthUser *oauth.OAuthUser, session sessions.Session, options oauthFindOrCreateOptions) (*oauthUserResolutionResult, error) {
	user := &model.User{}

	// Check if user already exists with new ID
	if provider.IsUserIDTaken(oauthUser.ProviderUserID) {
		err := provider.FillUserByProviderID(user, oauthUser.ProviderUserID)
		if err != nil {
			return nil, err
		}
		// Check if user has been deleted
		if user.Id == 0 {
			return nil, &OAuthUserDeletedError{}
		}
		return &oauthUserResolutionResult{User: user}, nil
	}

	// Try to find user with legacy ID (for GitHub migration from login to numeric ID)
	if legacyID, ok := oauthUser.Extra["legacy_id"].(string); ok && legacyID != "" {
		if _, ok := provider.(*oauth.GitHubProvider); ok && provider.IsUserIDTaken(legacyID) {
			err := provider.FillUserByProviderID(user, legacyID)
			if err != nil {
				return nil, err
			}
			if user.Id != 0 {
				// Found user with legacy ID, migrate to new ID
				common.SysLog(fmt.Sprintf("[OAuth] Migrating user %d from legacy_id=%s to new_id=%s",
					user.Id, legacyID, oauthUser.ProviderUserID))
				if err := user.UpdateGitHubId(oauthUser.ProviderUserID); err != nil {
					common.SysError(fmt.Sprintf("[OAuth] Failed to migrate user %d: %s", user.Id, err.Error()))
					// Continue with login even if migration fails
				}
				return &oauthUserResolutionResult{User: user}, nil
			}
		}
	}

	if options.AllowAutoMergeByEmail {
		if oauthUser.EmailVerified != nil && !*oauthUser.EmailVerified {
			// IdP 明确说这个邮箱未验证：把它当成身份凭据合并账户，等于任何
			// 能在 IdP 侧填进受害者邮箱的人都能接管本地账户。
			common.SysLog(fmt.Sprintf("[OAuth] skip auto merge by email: provider %s reports email_verified=false", provider.GetName()))
		} else {
			mergedUser, err := findOAuthMergeCandidateByEmail(oauthUser.Email)
			if err != nil {
				return nil, err
			}
			if mergedUser != nil {
				if customBindingProvider, ok := provider.(oauth.CustomBindingProvider); ok {
					if err := ensureUserHasNoCustomProviderBinding(mergedUser.Id, customBindingProvider.GetProviderId()); err != nil {
						return nil, err
					}
				}
				return &oauthUserResolutionResult{
					User:                 mergedUser,
					BindAfterStatusCheck: true,
					EmailMergeTriggered:  true,
				}, nil
			}
		}
	}

	// User doesn't exist, create new user if registration is enabled
	if !options.AllowAutoRegister {
		return nil, &OAuthAutoRegisterDisabledError{}
	}
	if !common.RegisterEnabled {
		return nil, &OAuthRegistrationDisabledError{}
	}

	// Set up new user
	user.Username = provider.GetProviderPrefix() + strconv.Itoa(model.GetMaxUserId()+1)

	if oauthUser.Username != "" {
		if exists, err := model.CheckUserExistOrDeleted(oauthUser.Username, ""); err == nil && !exists {
			// 防止索引退化
			if len(oauthUser.Username) <= model.UserNameMaxLength {
				user.Username = oauthUser.Username
			}
		}
	}

	if oauthUser.DisplayName != "" {
		user.DisplayName = oauthUser.DisplayName
	} else if oauthUser.Username != "" {
		user.DisplayName = oauthUser.Username
	} else {
		user.DisplayName = provider.GetName() + " User"
	}
	if oauthUser.Email != "" {
		user.Email = resolveOAuthRegistrationEmail(oauthUser.Email)
	}
	user.Role = normalizeOAuthInitialRole(options.InitialRole)
	if strings.TrimSpace(options.InitialGroup) != "" {
		user.Group = strings.TrimSpace(options.InitialGroup)
	}
	user.Status = common.UserStatusEnabled

	// Handle affiliate code. A database failure must abort registration:
	// silently dropping the invitation would lose both parties' rewards.
	affiliateCode := strings.TrimSpace(options.AffiliateCode)
	if affiliateCode == "" {
		if affCode, ok := session.Get("aff").(string); ok {
			affiliateCode = strings.TrimSpace(affCode)
		}
	}
	inviterId, err := model.ResolveInviterIdByAffCode(affiliateCode)
	if err != nil {
		return nil, err
	}

	// Use transaction to ensure user creation and OAuth binding are atomic
	if customBindingProvider, ok := provider.(oauth.CustomBindingProvider); ok {
		// Custom provider: create user and binding in a transaction
		err := model.DB.Transaction(func(tx *gorm.DB) error {
			// Create user
			if err := user.InsertWithTx(tx, inviterId); err != nil {
				return err
			}

			// Create OAuth binding
			binding := &model.UserOAuthBinding{
				UserId:         user.Id,
				ProviderId:     customBindingProvider.GetProviderId(),
				ProviderUserId: oauthUser.ProviderUserID,
			}
			if err := model.CreateUserOAuthBindingWithTx(tx, binding); err != nil {
				return err
			}

			return nil
		})
		if err != nil {
			return nil, err
		}

		// Perform post-transaction tasks (logs, sidebar config, inviter rewards)
		user.FinalizeOAuthUserCreation(inviterId)
	} else {
		// Built-in provider: create user and update provider ID in a transaction
		err := model.DB.Transaction(func(tx *gorm.DB) error {
			// Create user
			if err := user.InsertWithTx(tx, inviterId); err != nil {
				return err
			}

			// Set the provider user ID on the user model and update
			provider.SetProviderUserID(user, oauthUser.ProviderUserID)
			if err := tx.Model(user).Updates(map[string]interface{}{
				"github_id":   user.GitHubId,
				"discord_id":  user.DiscordId,
				"oidc_id":     user.OidcId,
				"linux_do_id": user.LinuxDOId,
				"wechat_id":   user.WeChatId,
				"telegram_id": user.TelegramId,
			}).Error; err != nil {
				return err
			}

			return nil
		})
		if err != nil {
			return nil, err
		}

		// Perform post-transaction tasks
		user.FinalizeOAuthUserCreation(inviterId)
	}

	return &oauthUserResolutionResult{
		User:                  user,
		AutoRegisterTriggered: true,
	}, nil
}

func findOAuthMergeCandidateByEmail(email string) (*model.User, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return nil, nil
	}
	var users []*model.User
	if err := model.DB.Unscoped().Where("email = ?", email).Limit(2).Find(&users).Error; err != nil {
		return nil, err
	}
	if len(users) == 0 {
		return nil, nil
	}
	if len(users) > 1 {
		return nil, fmt.Errorf("multiple users matched email %s, auto merge is not allowed", email)
	}
	if users[0].DeletedAt.Valid {
		return nil, &OAuthUserDeletedError{}
	}
	return users[0], nil
}

func ensureProviderBindingAvailableForUser(user *model.User, provider oauth.Provider, oauthUser *oauth.OAuthUser) error {
	if user == nil || provider == nil || oauthUser == nil {
		return nil
	}

	if err := ensureProviderUserIDAvailableForUser(user.Id, provider, oauthUser.ProviderUserID); err != nil {
		return err
	}

	if legacyID, ok := oauthUser.Extra["legacy_id"].(string); ok {
		legacyID = strings.TrimSpace(legacyID)
		if legacyID != "" && legacyID != strings.TrimSpace(oauthUser.ProviderUserID) {
			if err := ensureProviderUserIDAvailableForUser(user.Id, provider, legacyID); err != nil {
				return err
			}
		}
	}

	if customBindingProvider, ok := provider.(oauth.CustomBindingProvider); ok {
		return ensureCustomProviderBindingAvailable(user.Id, customBindingProvider.GetProviderId(), oauthUser.ProviderUserID)
	}

	return ensureBuiltInProviderBindingAvailable(user, provider, oauthUser)
}

func ensureProviderUserIDAvailableForUser(userID int, provider oauth.Provider, providerUserID string) error {
	providerUserID = strings.TrimSpace(providerUserID)
	if providerUserID == "" || !provider.IsUserIDTaken(providerUserID) {
		return nil
	}

	boundUser := &model.User{}
	if err := provider.FillUserByProviderID(boundUser, providerUserID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if boundUser.Id == userID {
		return nil
	}
	return &OAuthAlreadyBoundError{Provider: provider.GetName()}
}

func ensureCustomProviderBindingAvailable(userID, providerID int, providerUserID string) error {
	binding, err := model.GetUserOAuthBinding(userID, providerID)
	if err == gorm.ErrRecordNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	if strings.TrimSpace(binding.ProviderUserId) == strings.TrimSpace(providerUserID) {
		return nil
	}
	return fmt.Errorf("user already has a binding for provider %d", providerID)
}

func ensureUserHasNoCustomProviderBinding(userID, providerID int) error {
	_, err := model.GetUserOAuthBinding(userID, providerID)
	if err == gorm.ErrRecordNotFound {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("user already has a binding for provider %d", providerID)
}

func ensureBuiltInProviderBindingAvailable(user *model.User, provider oauth.Provider, oauthUser *oauth.OAuthUser) error {
	if user == nil || provider == nil || oauthUser == nil {
		return nil
	}

	currentID := strings.TrimSpace(getBuiltInProviderBinding(user, provider))
	if currentID == "" || currentID == strings.TrimSpace(oauthUser.ProviderUserID) {
		return nil
	}

	if legacyID, ok := oauthUser.Extra["legacy_id"].(string); ok {
		if strings.TrimSpace(legacyID) != "" && currentID == strings.TrimSpace(legacyID) {
			return nil
		}
	}

	return &OAuthAlreadyBoundError{Provider: provider.GetName()}
}

func getBuiltInProviderBinding(user *model.User, provider oauth.Provider) string {
	switch provider.(type) {
	case *oauth.GitHubProvider:
		return user.GitHubId
	case *oauth.DiscordProvider:
		return user.DiscordId
	case *oauth.OIDCProvider:
		return user.OidcId
	case *oauth.LinuxDOProvider:
		return user.LinuxDOId
	default:
		return ""
	}
}

// bindOAuthIdentityToUser 把外部身份写入指定账户。绑定写入没有请求上下文
// 可用（桌面确认链路从后台执行），所以等待上限只能靠键锁自身的
// acquireTimeout；查重与写入同锁内完成，两个会话并发绑同一身份时后者
// 显式失败，而不是双双静默成功留下双重身份行。
func bindOAuthIdentityToUser(user *model.User, provider oauth.Provider, providerUserID string) error {
	lockKeys := oauthIdentityLockKeys(provider, providerUserID)
	if len(lockKeys) == 0 {
		return bindOAuthIdentityToUserLocked(user, provider, providerUserID)
	}
	return common.WithKeyLocks(context.Background(), lockKeys, registerIdentityLockTimeout, registerIdentityLockTTL, func() error {
		return bindOAuthIdentityToUserLocked(user, provider, providerUserID)
	})
}

func bindOAuthIdentityToUserLocked(user *model.User, provider oauth.Provider, providerUserID string) error {
	if customBindingProvider, ok := provider.(oauth.CustomBindingProvider); ok {
		return model.UpdateUserOAuthBinding(user.Id, customBindingProvider.GetProviderId(), providerUserID)
	}
	provider.SetProviderUserID(user, providerUserID)
	return user.Update(false)
}

func normalizeOAuthInitialRole(role int) int {
	switch role {
	case common.RoleGuestUser, common.RoleCommonUser, common.RoleAdminUser:
		return role
	default:
		return common.RoleCommonUser
	}
}

const (
	oauthSyncDisplayNameMaxLength = 20
	oauthSyncEmailMaxLength       = 50
)

type oauthUserSyncOptions struct {
	ProviderName           string
	SyncUsernameOnLogin    bool
	SyncDisplayNameOnLogin bool
	SyncEmailOnLogin       bool
	SyncGroupOnLogin       bool
	SyncRoleOnLogin        bool
	NextGroup              string
	NextRole               int
}

func syncOAuthUserLoginAttributes(user *model.User, oauthUser *oauth.OAuthUser, options oauthUserSyncOptions) error {
	if user == nil {
		return fmt.Errorf("user is nil")
	}
	if oauthUser == nil {
		return fmt.Errorf("oauth user is nil")
	}

	changes := make([]string, 0, 5)
	skips := make([]string, 0, 3)

	if options.SyncUsernameOnLogin {
		nextUsername := strings.TrimSpace(oauthUser.Username)
		switch {
		case nextUsername == "":
		case len(nextUsername) > model.UserNameMaxLength:
			skips = append(skips, fmt.Sprintf("username 超过 %d 个字符", model.UserNameMaxLength))
		case nextUsername == user.Username:
		default:
			available, err := isOAuthSyncFieldAvailable("username", nextUsername, user.Id)
			if err != nil {
				return err
			}
			if !available {
				skips = append(skips, fmt.Sprintf("username %s 已被占用", safeOAuthAuditValue(nextUsername)))
			} else {
				changes = append(changes, fmt.Sprintf("username %s -> %s", safeOAuthAuditValue(user.Username), safeOAuthAuditValue(nextUsername)))
				user.Username = nextUsername
			}
		}
	}

	if options.SyncDisplayNameOnLogin {
		nextDisplayName := strings.TrimSpace(oauthUser.DisplayName)
		switch {
		case nextDisplayName == "":
		case len(nextDisplayName) > oauthSyncDisplayNameMaxLength:
			skips = append(skips, fmt.Sprintf("display_name 超过 %d 个字符", oauthSyncDisplayNameMaxLength))
		case nextDisplayName == user.DisplayName:
		default:
			changes = append(changes, fmt.Sprintf("display_name %s -> %s", safeOAuthAuditValue(user.DisplayName), safeOAuthAuditValue(nextDisplayName)))
			user.DisplayName = nextDisplayName
		}
	}

	if options.SyncEmailOnLogin {
		nextEmail := strings.TrimSpace(oauthUser.Email)
		switch {
		case nextEmail == "":
		case len(nextEmail) > oauthSyncEmailMaxLength:
			skips = append(skips, fmt.Sprintf("email 超过 %d 个字符", oauthSyncEmailMaxLength))
		case nextEmail == user.Email:
		default:
			available, err := isOAuthSyncFieldAvailable("email", nextEmail, user.Id)
			if err != nil {
				return err
			}
			if !available {
				skips = append(skips, fmt.Sprintf("email %s 已被其他用户占用", safeOAuthAuditValue(nextEmail)))
			} else {
				changes = append(changes, fmt.Sprintf("email %s -> %s", safeOAuthAuditValue(user.Email), safeOAuthAuditValue(nextEmail)))
				user.Email = nextEmail
			}
		}
	}

	if options.SyncGroupOnLogin {
		group := strings.TrimSpace(options.NextGroup)
		if group != "" && group != user.Group {
			changes = append(changes, fmt.Sprintf("group %s -> %s", safeOAuthAuditValue(user.Group), group))
			user.Group = group
		}
	}

	oldRole := user.Role
	roleChanged := false
	if options.SyncRoleOnLogin && isOAuthSyncRole(options.NextRole) && options.NextRole != user.Role {
		changes = append(changes, fmt.Sprintf("role %s -> %s", oauthRoleLabel(user.Role), oauthRoleLabel(options.NextRole)))
		user.Role = options.NextRole
		roleChanged = true
	}

	if len(changes) == 0 && len(skips) == 0 {
		return nil
	}

	if len(changes) > 0 {
		if err := ensureOAuthSidebarForRoleChange(user, oldRole, user.Role); err != nil {
			common.SysLog(fmt.Sprintf("[OAuth] Failed to align sidebar for user %d after role sync: %v", user.Id, err))
		}
		// Role 不走 Update 的整对象回写（快照可能早于管理员的并发调整），
		// 只在这里显式写目标值。
		if roleChanged {
			if err := model.UpdateUserRole(user.Id, user.Role); err != nil {
				return err
			}
		}
		if err := user.Update(false); err != nil {
			return err
		}
	}

	logParts := make([]string, 0, 2)
	if len(changes) > 0 {
		logParts = append(logParts, "变更："+strings.Join(changes, "，"))
	}
	if len(skips) > 0 {
		logParts = append(logParts, "跳过："+strings.Join(skips, "，"))
	}
	content := fmt.Sprintf("外部登录同步用户属性（%s）：%s", options.ProviderName, strings.Join(logParts, "；"))
	model.RecordLog(user.Id, model.LogTypeSystem, content)
	common.SysLog(fmt.Sprintf("[OAuth] %s", content))
	return nil
}

func isOAuthSyncFieldAvailable(field string, value string, userID int) (bool, error) {
	var existing model.User
	err := model.DB.Unscoped().Where(field+" = ? AND id <> ?", value, userID).First(&existing).Error
	if err == nil {
		return false, nil
	}
	if err == gorm.ErrRecordNotFound {
		return true, nil
	}
	return false, err
}

func ensureOAuthSidebarForRoleChange(user *model.User, oldRole int, newRole int) error {
	if user == nil || oldRole == newRole || newRole != common.RoleAdminUser {
		return nil
	}

	defaultConfig := generateDefaultSidebarConfig(newRole)
	if defaultConfig == "" {
		return nil
	}

	defaultSidebar := make(map[string]any)
	if err := common.UnmarshalJsonStr(defaultConfig, &defaultSidebar); err != nil {
		return err
	}

	adminSection, ok := defaultSidebar["admin"]
	if !ok {
		return nil
	}

	setting := user.GetSetting()
	sidebar := make(map[string]any)
	if raw := strings.TrimSpace(setting.SidebarModules); raw != "" {
		if err := common.UnmarshalJsonStr(raw, &sidebar); err != nil {
			return err
		}
	}
	if _, exists := sidebar["admin"]; exists {
		return nil
	}

	sidebar["admin"] = adminSection
	setting.SidebarModules = common.MapToJsonStr(sidebar)
	user.SetSetting(setting)
	return nil
}

func isOAuthSyncRole(role int) bool {
	switch role {
	case common.RoleCommonUser, common.RoleAdminUser:
		return true
	default:
		return false
	}
}

func oauthRoleLabel(role int) string {
	switch role {
	case common.RoleAdminUser:
		return "admin"
	case common.RoleCommonUser:
		return "common"
	case common.RoleGuestUser:
		return "guest"
	case common.RoleRootUser:
		return "root"
	default:
		return strconv.Itoa(role)
	}
}

func safeOAuthAuditValue(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "(empty)"
	}
	return value
}

// resolveOAuthRegistrationEmail decides which email a newly auto-registered
// OAuth user may claim. The IdP asserts the address; the local email column is
// not unique, so writing it unconditionally lets two accounts share an address.
// ResetUserPasswordByEmail rewrites the password of every row matching an
// address and returns the new plaintext to the caller, so a shared address is a
// cross-account takeover. When the asserted address is already held the new
// account is created without an email (the same skip-and-record rule the
// SyncEmailOnLogin path already applies); the user can bind it later.
func resolveOAuthRegistrationEmail(email string) string {
	email = strings.TrimSpace(email)
	if email == "" {
		return ""
	}
	if len(email) > oauthSyncEmailMaxLength {
		return ""
	}
	if model.IsEmailAlreadyTaken(email) {
		return ""
	}
	return email
}

// Error types for OAuth
type OAuthUserDeletedError struct{}

func (e *OAuthUserDeletedError) Error() string {
	return "user has been deleted"
}

type OAuthAlreadyBoundError struct {
	Provider string
}

func (e *OAuthAlreadyBoundError) Error() string {
	return "oauth account is already bound"
}

type OAuthRegistrationDisabledError struct{}

func (e *OAuthRegistrationDisabledError) Error() string {
	return "registration is disabled"
}

type OAuthAutoRegisterDisabledError struct{}

func (e *OAuthAutoRegisterDisabledError) Error() string {
	return "provider auto registration is disabled"
}

func handleOAuthUserError(c *gin.Context, err error) {
	switch err.(type) {
	case *OAuthUserDeletedError:
		common.ApiErrorI18n(c, i18n.MsgOAuthUserDeleted)
	case *OAuthRegistrationDisabledError, *OAuthAutoRegisterDisabledError:
		common.ApiErrorI18n(c, i18n.MsgUserRegisterDisabled)
	default:
		if errors.Is(err, common.ErrKeyLockTimeout) {
			common.ApiErrorMsg(c, "该身份正在完成登录或绑定，请稍后重试")
			return
		}
		common.ApiError(c, err)
	}
}

// handleOAuthError handles OAuth errors and returns translated message
func handleOAuthError(c *gin.Context, err error) {
	switch e := err.(type) {
	case *oauth.OAuthError:
		if e.Params != nil {
			common.ApiErrorI18n(c, e.MsgKey, e.Params)
		} else {
			common.ApiErrorI18n(c, e.MsgKey)
		}
	case *oauth.AccessDeniedError:
		common.ApiErrorMsg(c, e.Message)
	case *oauth.TrustLevelError:
		common.ApiErrorI18n(c, i18n.MsgOAuthTrustLevelLow)
	default:
		common.ApiError(c, err)
	}
}
