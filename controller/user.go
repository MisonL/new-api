package controller

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
)

type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func Login(c *gin.Context) {
	if !common.PasswordLoginEnabled {
		common.ApiErrorI18n(c, i18n.MsgUserPasswordLoginDisabled)
		return
	}
	var loginRequest LoginRequest
	err := common.DecodeJson(c.Request.Body, &loginRequest)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	username := loginRequest.Username
	password := loginRequest.Password
	if username == "" || password == "" {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	// 登录 CSRF 防线：浏览器请求的 Origin 必须与网关同站。放在密码校验
	// 之前，跨站表单在触碰数据库与哈希之前就被拒绝。
	if loginRequestBlockedByOrigin(c) {
		common.ApiErrorMsg(c, "跨站登录请求被拒绝")
		return
	}
	attemptKey := loginAttemptKey(username)
	if !loginAttempts.Allow(attemptKey) {
		// 冷却期内的文案与普通失败保持一致，不把「该账号存在且已被
		// 反复尝试」暴露给正在撞库的一方。
		common.ApiErrorI18n(c, i18n.MsgUserUsernameOrPasswordError)
		return
	}
	user := model.User{
		Username: username,
		Password: password,
	}
	err = user.ValidateAndFill()
	if err != nil {
		switch {
		case errors.Is(err, model.ErrDatabase):
			common.SysLog(fmt.Sprintf("Login database error for user %s: %v", username, err))
			common.ApiErrorI18n(c, i18n.MsgDatabaseError)
		case errors.Is(err, model.ErrUserEmptyCredentials):
			common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		default:
			loginAttempts.RecordFailure(attemptKey)
			common.ApiErrorI18n(c, i18n.MsgUserUsernameOrPasswordError)
		}
		return
	}
	loginAttempts.Clear(attemptKey)

	// 密码校验通过后统一走 setupLogin：二次验证门控与其它登录路径共用同一处
	// 收口（见 setupLoginWithResult），密码表单不再单独维护一份。
	setupLogin(&user, c)
}

// 会话键。pending_* 是挑战期间等待二次验证的账号，twofa_verified_user_id 记录
// 当前会话已经为该用户通过过二次验证。身份相关的键与 middleware 校验侧共享，
// 定义在 constant 包里，签发与校验不能各写一份字符串。
const (
	sessionKeyPendingUsername = "pending_username"
	sessionKeyPendingUserID   = "pending_user_id"
	// sessionKeyPendingSessionEpoch 是发出 2FA 挑战时的会话世代，完成阶段与当前
	// 世代比对，改密即作废这个挑战。
	sessionKeyPendingSessionEpoch = "pending_session_epoch"
	// sessionKeyTwoFAVerifiedUserID 的生命周期与会话一致：同一个会话再次登录同一
	// 用户不再重复索要验证码；换成别的账号登录时会被丢弃。
	sessionKeyTwoFAVerifiedUserID = "twofa_verified_user_id"
)

// setup session & cookies and then return user info
func setupLogin(user *model.User, c *gin.Context) {
	_, _ = setupLoginWithResult(user, c)
}

// setupLoginWithResult 是会话签发的唯一收口：密码、GitHub/OIDC/Discord/LinuxDO/
// 微信/Telegram、Passkey、自定义 OAuth 以及桌面端 handoff 全部经过这里，因此二次
// 验证门控也放在这里，任何一条路径都无法在缺少第二因素时拿到会话。
//
// 未签发会话时第二个返回值说明原因，供审计使用："twofa_required"（已写入挑战响应，
// 等待 Verify2FALogin）、"session_save_failed"、"twofa_check_failed"。
func setupLoginWithResult(user *model.User, c *gin.Context) (bool, string) {
	// 禁用账号不签发会话。这是会话签发的唯一收口，密码、OAuth、微信、
	// Telegram、Passkey、2FA 完成登录与桌面端 handoff 全部经过这里；此前
	// Telegram 登录与 Verify2FALogin 不检查状态，签发的是 status=disabled 的
	// 会话，违反"禁用账号不得签发会话"的不变量。
	if user == nil || user.Status != common.UserStatusEnabled {
		common.ApiErrorI18n(c, i18n.MsgAuthUserBanned)
		return false, "user_banned"
	}

	session := sessions.Default(c)

	// OAuth 登录走到会话签发即 state 校验已通过：在这里消费一次性 nonce，
	// 旧式回调（GitHub/OIDC/Discord/LinuxDO/微信/Telegram）因此不再留有
	// 会话存活期内的 state 重放窗口。consumeOAuthState 幂等，custom_oauth
	// 等已在响应前消费过的路径此处为空操作。2FA 挑战路径同样消费：挑战
	// 响应不是登录失败，重放同一个 state 仍不应通过。
	consumeOAuthState(c)

	// 直接读取 2FA 记录而不是用 IsTwoFAEnabled：后者在查询出错时返回 false（放行），
	// 门控不能把查询错误当成"没有开启二次验证"。
	twoFA, err := model.GetTwoFAByUserId(user.Id)
	if err != nil {
		common.ApiError(c, err)
		return false, "twofa_check_failed"
	}
	if twoFA != nil && twoFA.IsEnabled {
		verifiedUserID, _ := session.Get(sessionKeyTwoFAVerifiedUserID).(int)
		if verifiedUserID != user.Id {
			// 挑战期间丢弃别的账号留下的通过标记：它只对该标记所属用户有效。
			session.Delete(sessionKeyTwoFAVerifiedUserID)
			session.Set(sessionKeyPendingUsername, user.Username)
			session.Set(sessionKeyPendingUserID, user.Id)
			// 记录发出挑战时的会话世代：挑战 Cookie 默认活得比改密更久，
			// 完成阶段必须据此拒绝「改密前拿到 pending、改密后才交第二因素」
			// 的登录，否则旧密码仍能走通整条链路。
			session.Set(sessionKeyPendingSessionEpoch, user.SessionEpoch)
			if err := session.Save(); err != nil {
				common.ApiErrorI18n(c, i18n.MsgUserSessionSaveFailed)
				return false, "session_save_failed"
			}
			c.JSON(http.StatusOK, gin.H{
				"message": i18n.T(c, i18n.MsgUserRequire2FA),
				"success": true,
				"data": map[string]interface{}{
					"require_2fa": true,
				},
			})
			return false, "twofa_required"
		}
	} else {
		session.Delete(sessionKeyTwoFAVerifiedUserID)
	}

	session.Set("id", user.Id)
	session.Set("username", user.Username)
	session.Set("role", user.Role)
	session.Set("status", user.Status)
	session.Set("group", user.Group)
	// step-up 验证状态是会话级凭证，不绑定用户。同一浏览器换账号登录时
	// 必须清除，否则 B 会继承 A 在 300 秒内的安全验证，直接放行
	// 取渠道密钥这类敏感操作。
	middleware.ClearSecureVerificationState(session)
	// 记住签发时的会话世代：密码修改/重置会递增数据库里的值，authHelper
	// 比对不一致即拒绝这个 30 天 Cookie，实现服务端吊销。
	session.Set(constant.SessionKeyIDEpoch, user.SessionEpoch)
	err = session.Save()
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserSessionSaveFailed)
		return false, "session_save_failed"
	}
	c.JSON(http.StatusOK, gin.H{
		"message": "",
		"success": true,
		"data": map[string]any{
			"id":           user.Id,
			"username":     user.Username,
			"display_name": user.DisplayName,
			"role":         user.Role,
			"status":       user.Status,
			"group":        user.Group,
		},
	})
	return true, ""
}

func Logout(c *gin.Context) {
	// 会话 cookie 是客户端签名凭证：只清浏览器里的副本无法让被窃取的
	// cookie 失效（30 天有效期内仍可鉴权）。登出同时递增会话世代，吊销该
	// 用户已签发的全部会话（含其它设备——与改密同一机制的既定代价）。
	// 吊销失败只记日志：登出的第一职责是清掉本地会话，不能因此失败。
	//
	// 身份只能从会话本身取：本路由不能挂 UserAuth（登出必须对未登录访客幂等
	// 返回 200），所以 gin context 里从来没有 "id"。会话值只有在 cookie 通过
	// SESSION_SECRET 验签后才可读，未验签通过的请求没有可信身份，不吊销任何人。
	session := sessions.Default(c)
	if userId, ok := session.Get("id").(int); ok && userId > 0 {
		if err := model.BumpUserSessionEpoch(userId); err != nil {
			common.SysLog("failed to revoke user sessions on logout: " + err.Error())
		}
	}
	session.Clear()
	err := session.Save()
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"message": err.Error(),
			"success": false,
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"message": "",
		"success": true,
	})
}

var (
	errRegistrationIdentityTaken       = errors.New("registration: identity already taken")
	errRegistrationIdentityCheckFailed = errors.New("registration: identity check failed")
)

const (
	registerIdentityLockTimeout = 5 * time.Second
	registerIdentityLockTTL     = 30 * time.Second
)

func Register(c *gin.Context) {
	if !common.RegisterEnabled {
		common.ApiErrorI18n(c, i18n.MsgUserRegisterDisabled)
		return
	}
	if !common.PasswordRegisterEnabled {
		common.ApiErrorI18n(c, i18n.MsgUserPasswordRegisterDisabled)
		return
	}
	var user model.User
	err := common.DecodeJson(c.Request.Body, &user)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if err := common.Validate.Struct(&user); err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserInputInvalid, map[string]any{"Error": err.Error()})
		return
	}
	if common.EmailVerificationEnabled {
		if user.Email == "" || user.VerificationCode == "" {
			common.ApiErrorI18n(c, i18n.MsgUserEmailVerificationRequired)
			return
		}
		if !common.VerifyCodeWithKey(user.Email, user.VerificationCode, common.EmailVerificationPurpose) {
			common.ApiErrorI18n(c, i18n.MsgUserVerificationCodeError)
			return
		}
	}
	// 注册的占用检查与落库必须串行：两步之间没有唯一约束兜底，并发同邮箱/同名
	// 注册能同时通过检查，留下两个共享身份的行（邮箱非唯一索引，后续按邮箱
	// 重置密码会一次性影响全部同邮箱账户）。锁按邮箱与用户名分别持有，
	// Redis 下跨实例生效，无 Redis 时退回进程内互斥。
	lockKeys := []string{"register:username:" + strings.ToLower(user.Username)}
	if user.Email != "" {
		lockKeys = append(lockKeys, "register:email:"+strings.ToLower(user.Email))
	}
	affCode := user.AffCode // this code is the inviter's code, not the user's own code
	inviterId, err := model.ResolveInviterIdByAffCode(affCode)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgDatabaseError)
		common.SysLog("failed to resolve affiliate code: " + err.Error())
		return
	}
	registerErr := common.WithKeyLocks(c.Request.Context(), lockKeys, registerIdentityLockTimeout, registerIdentityLockTTL, func() error {
		exist, err := model.CheckUserExistOrDeleted(user.Username, user.Email)
		if err != nil {
			return fmt.Errorf("%w: %v", errRegistrationIdentityCheckFailed, err)
		}
		if exist {
			return errRegistrationIdentityTaken
		}
		cleanUser := model.User{
			Username:    user.Username,
			Password:    user.Password,
			DisplayName: user.Username,
			InviterId:   inviterId,
			Role:        common.RoleCommonUser, // 明确设置角色为普通用户
		}
		if common.EmailVerificationEnabled {
			cleanUser.Email = user.Email
		}
		return cleanUser.Insert(inviterId)
	})
	switch {
	case registerErr == nil:
	case errors.Is(registerErr, errRegistrationIdentityTaken):
		common.ApiErrorI18n(c, i18n.MsgUserExists)
		return
	case errors.Is(registerErr, errRegistrationIdentityCheckFailed):
		common.ApiErrorI18n(c, i18n.MsgDatabaseError)
		common.SysLog(registerErr.Error())
		return
	case errors.Is(registerErr, common.ErrKeyLockTimeout):
		common.ApiErrorI18n(c, i18n.MsgUserRegisterFailed)
		return
	default:
		common.ApiError(c, registerErr)
		return
	}

	// 获取插入后的用户ID
	var insertedUser model.User
	if err := model.DB.Where("username = ?", user.Username).First(&insertedUser).Error; err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserRegisterFailed)
		return
	}
	// 账户已落库，验证码不再可用：与 EmailBind 共用同一串码，不消费就能在
	// 有效期内再注册其他账户。失败路径（占用冲突等）不消费，用户可修正后重试。
	if common.EmailVerificationEnabled {
		common.DeleteKey(user.Email, common.EmailVerificationPurpose)
	}
	// 生成默认令牌
	if constant.GenerateDefaultToken {
		key, err := common.GenerateKey()
		if err != nil {
			common.ApiErrorI18n(c, i18n.MsgUserDefaultTokenFailed)
			common.SysLog("failed to generate token key: " + err.Error())
			return
		}
		// 生成默认令牌
		token := model.Token{
			UserId:             insertedUser.Id, // 使用插入后的用户ID
			Name:               user.Username + "的初始令牌",
			Key:                key,
			CreatedTime:        common.GetTimestamp(),
			AccessedTime:       common.GetTimestamp(),
			ExpiredTime:        -1,     // 永不过期
			RemainQuota:        500000, // 示例额度
			UnlimitedQuota:     true,
			ModelLimitsEnabled: false,
		}
		if setting.DefaultUseAutoGroup {
			token.Group = "auto"
		}
		if err := token.Insert(); err != nil {
			common.ApiErrorI18n(c, i18n.MsgCreateDefaultTokenErr)
			return
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func userListFilterFromQuery(c *gin.Context) model.UserListFilter {
	return model.UserListFilter{
		Keyword: c.Query("keyword"),
		Group:   c.Query("group"),
		Status:  c.QueryArray("status"),
		Role:    c.QueryArray("role"),
	}
}

func GetAllUsers(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	users, total, err := model.ListUsers(userListFilterFromQuery(c), pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}

	for i := range users {
		users[i] = users[i].ForAdminView()
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(users)

	common.ApiSuccess(c, pageInfo)
	return
}

func SearchUsers(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	users, total, err := model.ListUsers(userListFilterFromQuery(c), pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}

	for i := range users {
		users[i] = users[i].ForAdminView()
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(users)
	common.ApiSuccess(c, pageInfo)
	return
}

func GetUser(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	user, err := model.GetUserById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	myRole := c.GetInt("role")
	if myRole <= user.Role && myRole != common.RoleRootUser {
		common.ApiErrorI18n(c, i18n.MsgUserNoPermissionSameLevel)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    user.ForAdminView(),
	})
	return
}

func GenerateAccessToken(c *gin.Context) {
	id := c.GetInt("id")
	user, err := model.GetUserById(id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// get rand int 28-32
	randI := common.GetRandomInt(4)
	key, err := common.GenerateRandomKey(29 + randI)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgGenerateFailed)
		common.SysLog("failed to generate key: " + err.Error())
		return
	}
	user.SetAccessToken(key)

	if model.DB.Where("access_token = ?", user.AccessToken).First(user).RowsAffected != 0 {
		common.ApiErrorI18n(c, i18n.MsgUuidDuplicate)
		return
	}

	if err := user.Update(false); err != nil {
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    user.AccessToken,
	})
	return
}

type TransferAffQuotaRequest struct {
	Quota int `json:"quota" binding:"required"`
}

func TransferAffQuota(c *gin.Context) {
	id := c.GetInt("id")
	user, err := model.GetUserById(id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	tran := TransferAffQuotaRequest{}
	if err := c.ShouldBindJSON(&tran); err != nil {
		common.ApiError(c, err)
		return
	}
	err = user.TransferAffQuotaToQuota(tran.Quota)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserTransferFailed, map[string]any{"Error": err.Error()})
		return
	}
	common.ApiSuccessI18n(c, i18n.MsgUserTransferSuccess, nil)
}

func GetInvitationRecords(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	userId := c.GetInt("id")
	filter := model.InvitationRecordFilter{
		RecordType: c.Query("record_type"),
		Source:     c.Query("source"),
		Keyword:    c.Query("keyword"),
	}
	records, total, err := model.ListInvitationRecords(userId, filter, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	inviteeStats, err := model.ListInvitationInviteeStats(userId, filter, 8)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(records)
	common.ApiSuccess(c, gin.H{
		"items":         pageInfo.Items,
		"page":          pageInfo.Page,
		"page_size":     pageInfo.PageSize,
		"total":         pageInfo.Total,
		"invitee_stats": inviteeStats,
	})
}

func GetAffCode(c *gin.Context) {
	id := c.GetInt("id")
	user, err := model.GetUserById(id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if user.AffCode == "" {
		user.AffCode = common.GetRandomString(4)
		if err := user.Update(false); err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    user.AffCode,
	})
	return
}

func GetSelf(c *gin.Context) {
	id := c.GetInt("id")
	userRole := c.GetInt("role")
	user, err := model.GetUserById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// Hide admin remarks: set to empty to trigger omitempty tag, ensuring the remark field is not included in JSON returned to regular users
	user.Remark = ""

	// 计算用户权限信息
	permissions := calculateUserPermissions(userRole)

	// 获取用户设置并提取sidebar_modules
	userSetting := user.GetSetting()

	// 构建响应数据，包含用户信息和权限
	responseData := map[string]interface{}{
		"id":                 user.Id,
		"username":           user.Username,
		"display_name":       user.DisplayName,
		"role":               user.Role,
		"status":             user.Status,
		"email":              user.Email,
		"github_id":          user.GitHubId,
		"discord_id":         user.DiscordId,
		"oidc_id":            user.OidcId,
		"wechat_id":          user.WeChatId,
		"telegram_id":        user.TelegramId,
		"group":              user.Group,
		"quota":              user.Quota,
		"used_quota":         user.UsedQuota,
		"request_count":      user.RequestCount,
		"aff_code":           user.AffCode,
		"aff_count":          user.AffCount,
		"aff_quota":          user.AffQuota,
		"aff_history_quota":  user.AffHistoryQuota,
		"invite_rebate_rate": common.InviteRebateRate,
		"inviter_id":         user.InviterId,
		"linux_do_id":        user.LinuxDOId,
		"setting":            user.Setting,
		"stripe_customer":    user.StripeCustomer,
		"sidebar_modules":    userSetting.SidebarModules, // 正确提取sidebar_modules字段
		"permissions":        permissions,                // 新增权限字段
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    responseData,
	})
	return
}

// 计算用户权限的辅助函数
func calculateUserPermissions(userRole int) map[string]interface{} {
	permissions := map[string]interface{}{}

	// 根据用户角色计算权限
	if userRole == common.RoleRootUser {
		// 超级管理员不需要边栏设置功能
		permissions["sidebar_settings"] = false
		permissions["sidebar_modules"] = map[string]interface{}{}
	} else if userRole == common.RoleAdminUser {
		// 管理员可以设置边栏，但不包含系统设置功能
		permissions["sidebar_settings"] = true
		permissions["sidebar_modules"] = map[string]interface{}{
			"admin": map[string]interface{}{
				"setting": false, // 管理员不能访问系统设置
			},
		}
	} else {
		// 普通用户只能设置个人功能，不包含管理员区域
		permissions["sidebar_settings"] = true
		permissions["sidebar_modules"] = map[string]interface{}{
			"admin": false, // 普通用户不能访问管理员区域
		}
	}

	return permissions
}

// 根据用户角色生成默认的边栏配置
func generateDefaultSidebarConfig(userRole int) string {
	defaultConfig := map[string]interface{}{}

	// 聊天区域 - 所有用户都可以访问
	defaultConfig["chat"] = map[string]interface{}{
		"enabled":    true,
		"playground": true,
		"chat":       true,
	}

	// 控制台区域 - 所有用户都可以访问
	defaultConfig["console"] = map[string]interface{}{
		"enabled":    true,
		"detail":     true,
		"token":      true,
		"log":        true,
		"midjourney": true,
		"task":       true,
	}

	// 个人中心区域 - 所有用户都可以访问
	defaultConfig["personal"] = map[string]interface{}{
		"enabled":  true,
		"topup":    true,
		"personal": true,
	}

	// 管理员区域 - 根据角色决定
	if userRole == common.RoleAdminUser {
		// 管理员可以访问管理员区域，但不能访问系统设置
		defaultConfig["admin"] = map[string]interface{}{
			"enabled":    true,
			"channel":    true,
			"models":     true,
			"redemption": true,
			"user":       true,
			"setting":    false, // 管理员不能访问系统设置
		}
	} else if userRole == common.RoleRootUser {
		// 超级管理员可以访问所有功能
		defaultConfig["admin"] = map[string]interface{}{
			"enabled":    true,
			"channel":    true,
			"models":     true,
			"redemption": true,
			"user":       true,
			"setting":    true,
		}
	}
	// 普通用户不包含admin区域

	// 转换为JSON字符串
	configBytes, err := common.Marshal(defaultConfig)
	if err != nil {
		common.SysLog("生成默认边栏配置失败: " + err.Error())
		return ""
	}

	return string(configBytes)
}

func GetUserModels(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		id = c.GetInt("id")
	}
	user, err := model.GetUserCache(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	groups := service.GetUserUsableGroups(user.Group)
	var models []string
	for group := range groups {
		for _, g := range model.GetGroupEnabledModels(group) {
			if !common.StringsContains(models, g) {
				models = append(models, g)
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    models,
	})
	return
}

// refreshCurrentSessionEpoch 在用户修改自己的密码后，把递增后的会话世代写回
// 当前会话。改密码要吊销其它设备上的旧会话，但操作者本人不应该被顺带踢下线：
// 不刷新的话，改密成功的下一个请求就会因世代不一致返回 401。
func refreshCurrentSessionEpoch(c *gin.Context, userId int) {
	var current model.User
	if err := model.DB.Select("session_epoch").First(&current, userId).Error; err != nil {
		common.SysLog("failed to refresh session epoch: " + err.Error())
		return
	}
	session := sessions.Default(c)
	session.Set(constant.SessionKeyIDEpoch, current.SessionEpoch)
	if err := session.Save(); err != nil {
		common.SysLog("failed to save refreshed session epoch: " + err.Error())
	}
}

func UpdateUser(c *gin.Context) {
	var updatedUser model.User
	err := common.DecodeJson(c.Request.Body, &updatedUser)
	if err != nil || updatedUser.Id == 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if updatedUser.Password == "" {
		updatedUser.Password = "$I_LOVE_U" // make Validator happy :)
	}
	if err := common.Validate.Struct(&updatedUser); err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserInputInvalid, map[string]any{"Error": err.Error()})
		return
	}
	originUser, err := model.GetUserById(updatedUser.Id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	myRole := c.GetInt("role")
	if myRole <= originUser.Role && myRole != common.RoleRootUser {
		common.ApiErrorI18n(c, i18n.MsgUserNoPermissionHigherLevel)
		return
	}
	if myRole <= updatedUser.Role && myRole != common.RoleRootUser {
		common.ApiErrorI18n(c, i18n.MsgUserCannotCreateHigherLevel)
		return
	}
	if updatedUser.Password == "$I_LOVE_U" {
		updatedUser.Password = "" // rollback to what it should be
	}
	updatePassword := updatedUser.Password != ""
	if err := updatedUser.Edit(updatePassword); err != nil {
		common.ApiError(c, err)
		return
	}
	if updatePassword && updatedUser.Id == c.GetInt("id") {
		refreshCurrentSessionEpoch(c, updatedUser.Id)
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func AdminClearUserBinding(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	bindingType := strings.ToLower(strings.TrimSpace(c.Param("binding_type")))
	if bindingType == "" {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	user, err := model.GetUserById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	myRole := c.GetInt("role")
	if myRole <= user.Role && myRole != common.RoleRootUser {
		common.ApiErrorI18n(c, i18n.MsgUserNoPermissionSameLevel)
		return
	}

	if err := user.ClearBinding(bindingType); err != nil {
		common.ApiError(c, err)
		return
	}

	model.RecordLog(user.Id, model.LogTypeManage, fmt.Sprintf("admin cleared %s binding for user %s", bindingType, user.Username))

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "success",
	})
}

func UpdateSelf(c *gin.Context) {
	var requestData map[string]interface{}
	err := common.DecodeJson(c.Request.Body, &requestData)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	// 检查是否是用户设置更新请求 (sidebar_modules 或 language)
	if sidebarModules, sidebarExists := requestData["sidebar_modules"]; sidebarExists {
		userId := c.GetInt("id")
		user, err := model.GetUserById(userId, false)
		if err != nil {
			common.ApiError(c, err)
			return
		}

		// 获取当前用户设置
		currentSetting := user.GetSetting()

		// 更新sidebar_modules字段
		if sidebarModulesStr, ok := sidebarModules.(string); ok {
			currentSetting.SidebarModules = sidebarModulesStr
		}

		// 只写 setting 列：整对象 Update 会把读到的旧 Status/Role 一并写回，
		// 管理员在两次读取之间禁用或降权用户时会被偏好保存覆盖。
		if err := user.UpdateSettingOnly(currentSetting); err != nil {
			common.ApiErrorI18n(c, i18n.MsgUpdateFailed)
			return
		}

		common.ApiSuccessI18n(c, i18n.MsgUpdateSuccess, nil)
		return
	}

	// 检查是否是语言偏好更新请求
	if language, langExists := requestData["language"]; langExists {
		userId := c.GetInt("id")
		user, err := model.GetUserById(userId, false)
		if err != nil {
			common.ApiError(c, err)
			return
		}

		// 获取当前用户设置
		currentSetting := user.GetSetting()

		// 更新language字段
		if langStr, ok := language.(string); ok {
			currentSetting.Language = langStr
		}

		// 只写 setting 列，理由同上。
		if err := user.UpdateSettingOnly(currentSetting); err != nil {
			common.ApiErrorI18n(c, i18n.MsgUpdateFailed)
			return
		}

		common.ApiSuccessI18n(c, i18n.MsgUpdateSuccess, nil)
		return
	}

	// 原有的用户信息更新逻辑
	var user model.User
	requestDataBytes, err := common.Marshal(requestData)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	err = common.Unmarshal(requestDataBytes, &user)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	if user.Password == "" {
		user.Password = "$I_LOVE_U" // make Validator happy :)
	}
	if err := common.Validate.Struct(&user); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidInput)
		return
	}

	cleanUser := model.User{
		Id:          c.GetInt("id"),
		Username:    user.Username,
		Password:    user.Password,
		DisplayName: user.DisplayName,
	}
	if user.Password == "$I_LOVE_U" {
		user.Password = "" // rollback to what it should be
		cleanUser.Password = ""
	}
	updatePassword, err := checkUpdatePassword(user.OriginalPassword, user.Password, cleanUser.Id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := cleanUser.Update(updatePassword); err != nil {
		common.ApiError(c, err)
		return
	}
	if updatePassword {
		refreshCurrentSessionEpoch(c, cleanUser.Id)
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func checkUpdatePassword(originalPassword string, newPassword string, userId int) (updatePassword bool, err error) {
	var currentUser *model.User
	currentUser, err = model.GetUserById(userId, true)
	if err != nil {
		return
	}

	// 密码不为空,需要验证原密码
	// 支持第一次账号绑定时原密码为空的情况
	if !common.ValidatePasswordAndHash(originalPassword, currentUser.Password) && currentUser.Password != "" {
		err = fmt.Errorf("原密码错误")
		return
	}
	if newPassword == "" {
		return
	}
	updatePassword = true
	return
}

func DeleteUser(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// 用 Unscoped 读取：身份检查（IsEmailAlreadyTaken 等）刻意包含软删行，
	// 被注销账号的邮箱 / OAuth id 因此保持占用；硬删是唯一释放这些值的
	// 路径，若这里用 scoped 查询，软删行会读不到、管理员永远删不掉它，
	// 该身份就永久无法释放（既不能重新绑定，也无人能清理）。
	originUser, err := model.GetUserByIdUnscoped(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	myRole := c.GetInt("role")
	if myRole <= originUser.Role {
		common.ApiErrorI18n(c, i18n.MsgUserNoPermissionHigherLevel)
		return
	}
	err = model.HardDeleteUserById(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// 硬删必须同时清掉 user_oauth_bindings：身份检查 IsProviderUserIdTaken
	// 统计全量绑定行，孤儿绑定会让该 OAuth 身份在"已占用"与"用户不存在"之间
	// 永久卡死——登录流程既不注册也不合并（controller/oauth.go:399-402），
	// 而解绑接口只对仍存在的用户开放。与上方删除保持同一释放语义。
	if err := model.DeleteUserOAuthBindingsByUserId(id); err != nil {
		common.SysLog(fmt.Sprintf("failed to delete oauth bindings for user %d: %s", id, err.Error()))
	}
	// 硬删除后必须清理缓存：TokenAuth 只读 userCache.Status（middleware/auth.go:442），
	// 缓存不失效则被删用户的令牌在 TTL 内仍可用。DisableUser 已因同一原因清理两者，
	// 删除路径同样需要。日志按 DisableUser 的既有方式记录，不阻断主流程。
	if err := model.InvalidateUserCache(originUser.Id); err != nil {
		common.SysLog(fmt.Sprintf("failed to invalidate user cache for user %d: %s", originUser.Id, err.Error()))
	}
	if err := model.InvalidateUserTokensCache(originUser.Id); err != nil {
		common.SysLog(fmt.Sprintf("failed to invalidate tokens cache for user %d: %s", originUser.Id, err.Error()))
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
}

func DeleteSelf(c *gin.Context) {
	id := c.GetInt("id")
	// 读取失败时 GetUserById 返回零值用户（Role 为空），root 保护会被当成
	// 普通用户直接放行。删除不可逆，读不到角色必须中止。
	user, err := model.GetUserById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	if user.Role == common.RoleRootUser {
		common.ApiErrorI18n(c, i18n.MsgUserCannotDeleteRootUser)
		return
	}

	if err := model.DeleteUserById(id); err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func CreateUser(c *gin.Context) {
	var user model.User
	err := common.DecodeJson(c.Request.Body, &user)
	user.Username = strings.TrimSpace(user.Username)
	if err != nil || user.Username == "" || user.Password == "" {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if err := common.Validate.Struct(&user); err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserInputInvalid, map[string]any{"Error": err.Error()})
		return
	}
	if user.DisplayName == "" {
		user.DisplayName = user.Username
	}
	myRole := c.GetInt("role")
	if user.Role >= myRole {
		common.ApiErrorI18n(c, i18n.MsgUserCannotCreateHigherLevel)
		return
	}
	// Even for admin users, we cannot fully trust them!
	cleanUser := model.User{
		Username:    user.Username,
		Password:    user.Password,
		DisplayName: user.DisplayName,
		Role:        user.Role, // 保持管理员设置的角色
	}
	if strings.TrimSpace(user.Email) != "" {
		cleanUser.Email = strings.TrimSpace(user.Email)
	}
	// 与自助注册走同一把身份锁：email 不是唯一索引，并发建号（或与注册并发）
	// 可以不经过「已存在」检查就写出两个同邮箱账号，之后按邮箱重置密码会因
	// 多行命中而 fail-closed，这个邮箱就再也无法重置密码。
	emailLower := strings.ToLower(cleanUser.Email)
	lockKeys := []string{"register:username:" + strings.ToLower(cleanUser.Username)}
	if emailLower != "" {
		lockKeys = append(lockKeys, "register:email:"+emailLower)
	}
	createErr := common.WithKeyLocks(c.Request.Context(), lockKeys, registerIdentityLockTimeout, registerIdentityLockTTL, func() error {
		exist, err := model.CheckUserExistOrDeleted(cleanUser.Username, cleanUser.Email)
		if err != nil {
			return fmt.Errorf("%w: %v", errRegistrationIdentityCheckFailed, err)
		}
		if exist {
			return errRegistrationIdentityTaken
		}
		return cleanUser.Insert(0)
	})
	switch {
	case createErr == nil:
	case errors.Is(createErr, errRegistrationIdentityTaken):
		common.ApiErrorI18n(c, i18n.MsgUserExists)
		return
	case errors.Is(createErr, errRegistrationIdentityCheckFailed):
		common.ApiErrorI18n(c, i18n.MsgDatabaseError)
		common.SysLog(createErr.Error())
		return
	case errors.Is(createErr, common.ErrKeyLockTimeout):
		common.ApiErrorI18n(c, i18n.MsgUserRegisterFailed)
		return
	default:
		common.ApiError(c, createErr)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

type ManageRequest struct {
	Id     int    `json:"id"`
	Action string `json:"action"`
	Value  int    `json:"value"`
	Mode   string `json:"mode"`
}

// ManageUser Only admin user can do this
func ManageUser(c *gin.Context) {
	var req ManageRequest
	err := common.DecodeJson(c.Request.Body, &req)

	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	// Where(&User{Id: 0}) 不产生任何条件，Unscoped().First 会返回最低 ID 的
	// 用户（通常是 root），后面的 `user.Id == 0` 检查永远不会命中。必须先
	// 拦下无效 ID，避免 add_quota 等操作落到错误目标上。
	if req.Id <= 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	user := model.User{
		Id: req.Id,
	}
	// Fill attributes
	model.DB.Unscoped().Where(&user).First(&user)
	if user.Id == 0 {
		common.ApiErrorI18n(c, i18n.MsgUserNotExists)
		return
	}
	myRole := c.GetInt("role")
	if myRole <= user.Role && myRole != common.RoleRootUser {
		common.ApiErrorI18n(c, i18n.MsgUserNoPermissionHigherLevel)
		return
	}
	switch req.Action {
	case "disable":
		user.Status = common.UserStatusDisabled
		if user.Role == common.RoleRootUser {
			common.ApiErrorI18n(c, i18n.MsgUserCannotDisableRootUser)
			return
		}
	case "enable":
		user.Status = common.UserStatusEnabled
	case "delete":
		if user.Role == common.RoleRootUser {
			common.ApiErrorI18n(c, i18n.MsgUserCannotDeleteRootUser)
			return
		}
		if err := user.Delete(); err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
		// 删除用户后，强制清理 Redis 中所有该用户令牌的缓存，
		// 避免已缓存的令牌在 TTL 过期前仍能通过 TokenAuth 校验。
		if err := model.InvalidateUserTokensCache(user.Id); err != nil {
			common.SysLog(fmt.Sprintf("failed to invalidate tokens cache for user %d: %s", user.Id, err.Error()))
		}
		// 删除后必须在此返回，不能落入 switch 之后的 user.Update(false)：
		// 用户行已被软删，Update 内部的 DB.First 会 not found（错误被忽略），
		// 但末尾的 updateUserCache 会把已删用户以原状态写回 Redis，
		// 而 TokenAuth 只查 userCache.Status，缓存 TTL 内会继续放行该用户。
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
			"data": model.User{
				Role:   user.Role,
				Status: user.Status,
			},
		})
		return
	case "promote":
		if myRole != common.RoleRootUser {
			common.ApiErrorI18n(c, i18n.MsgUserAdminCannotPromote)
			return
		}
		if user.Role >= common.RoleAdminUser {
			common.ApiErrorI18n(c, i18n.MsgUserAlreadyAdmin)
			return
		}
		user.Role = common.RoleAdminUser
	case "demote":
		if user.Role == common.RoleRootUser {
			common.ApiErrorI18n(c, i18n.MsgUserCannotDemoteRootUser)
			return
		}
		if user.Role == common.RoleCommonUser {
			common.ApiErrorI18n(c, i18n.MsgUserAlreadyCommon)
			return
		}
		user.Role = common.RoleCommonUser
	case "add_quota":
		adminName := c.GetString("username")
		adminId := c.GetInt("id")
		adminInfo := map[string]interface{}{
			"admin_id":       adminId,
			"admin_username": adminName,
		}
		switch req.Mode {
		case "add":
			if req.Value <= 0 {
				common.ApiErrorI18n(c, i18n.MsgUserQuotaChangeZero)
				return
			}
			if err := model.IncreaseUserQuota(user.Id, req.Value, true); err != nil {
				common.ApiError(c, err)
				return
			}
			model.RecordLogWithAdminInfo(user.Id, model.LogTypeManage,
				fmt.Sprintf("管理员增加用户额度 %s", logger.LogQuota(req.Value)), adminInfo)
		case "subtract":
			if req.Value <= 0 {
				common.ApiErrorI18n(c, i18n.MsgUserQuotaChangeZero)
				return
			}
			if err := model.DecreaseUserQuota(user.Id, req.Value, true); err != nil {
				common.ApiError(c, err)
				return
			}
			model.RecordLogWithAdminInfo(user.Id, model.LogTypeManage,
				fmt.Sprintf("管理员减少用户额度 %s", logger.LogQuota(req.Value)), adminInfo)
		case "override":
			oldQuota := user.Quota
			if err := model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", req.Value).Error; err != nil {
				common.ApiError(c, err)
				return
			}
			// 与 add/subtract 的缓存同步对齐：add/subtract 走 Increase/DecreaseUserQuota
			// 会同步 Redis 额度，override 直写数据库，不失效缓存则 GetUserQuota 在
			// TTL（默认 60s）内继续返回旧额度，鉴权与预扣费按旧值判定。
			if err := model.InvalidateUserCache(user.Id); err != nil {
				common.SysLog(fmt.Sprintf("failed to invalidate user cache for user %d: %s", user.Id, err.Error()))
			}
			model.RecordLogWithAdminInfo(user.Id, model.LogTypeManage,
				fmt.Sprintf("管理员覆盖用户额度从 %s 为 %s", logger.LogQuota(oldQuota), logger.LogQuota(req.Value)), adminInfo)
		default:
			common.ApiErrorI18n(c, i18n.MsgInvalidParams)
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
		})
		return
	}

	// Status/Role 是管理员裁决，Update 的整对象回写已不再写这两列（调用方
	// 手里的快照可能早于其它管理员的并发变更）。这里只显式写动作实际改的
	// 那一列。
	switch req.Action {
	case "disable", "enable":
		if err := model.UpdateUserStatus(user.Id, user.Status); err != nil {
			common.ApiError(c, err)
			return
		}
	case "promote", "demote":
		if err := model.UpdateUserRole(user.Id, user.Role); err != nil {
			common.ApiError(c, err)
			return
		}
	default:
		if err := user.Update(false); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	// 禁用 / 角色调整后，强制失效用户缓存与其全部令牌缓存，
	// 避免在 Redis TTL 过期前仍使用旧状态（尤其是禁用后仍可发起请求的问题）。
	// InvalidateUserCache 会让下一次 GetUserCache 从数据库重新加载，
	// InvalidateUserTokensCache 则确保令牌侧的缓存也同步刷新。
	if req.Action == "disable" || req.Action == "promote" || req.Action == "demote" {
		if err := model.InvalidateUserCache(user.Id); err != nil {
			common.SysLog(fmt.Sprintf("failed to invalidate user cache for user %d: %s", user.Id, err.Error()))
		}
		if err := model.InvalidateUserTokensCache(user.Id); err != nil {
			common.SysLog(fmt.Sprintf("failed to invalidate tokens cache for user %d: %s", user.Id, err.Error()))
		}
	}
	clearUser := model.User{
		Role:   user.Role,
		Status: user.Status,
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    clearUser,
	})
	return
}

type emailBindRequest struct {
	Email string `json:"email"`
	Code  string `json:"code"`
	// Password是账户当前密码。账户已有密码时，绑定/更换恢复邮箱属于
	//登录凭据变更，必须再次验证密码：只凭会话 Cookie就能改写恢复邮箱，
	//随后用密码重置接口拿到新密码即可接管账户，改密也收不回来。
	Password string `json:"password"`
}

func EmailBind(c *gin.Context) {
	user, err := getSessionUser(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var req emailBindRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiError(c, errors.New("invalid request body"))
		return
	}
	// FillUserById刻意不回填密码哈希，需要校验时必须显式读 password列。
	currentUser, err := model.GetUserById(user.Id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if currentUser.Password != "" {
		if req.Password == "" || !common.ValidatePasswordAndHash(req.Password, currentUser.Password) {
			common.ApiErrorI18n(c, i18n.MsgUserOriginalPasswordError)
			return
		}
	}

	email := req.Email
	code := req.Code
	if !common.VerifyCodeWithKey(email, code, common.EmailVerificationPurpose) {
		common.ApiErrorI18n(c, i18n.MsgUserVerificationCodeError)
		return
	}
	user.Email = email
	// 发码时查过占用，但验证码有效期 10 分钟，期间邮箱可能被他人注册占用
	// （Register 有自己的占用检查并成功落库）。Email 列非唯一索引，重复
	// email 落库后 ResetUserPasswordByEmail 会按邮箱更新所有账户并把新
	// 密码返回给请求者，形成跨账户影响，因此绑定时必须复查。
	// 复查要排除调用者自己那一行：OAuth 登录会先把 IdP 的邮箱同步到本地账户，
	// 用户随后走一次"绑定"确认属于幂等操作，用 IsEmailAlreadyTaken 会把自己
	// 判成占用者而报冲突。
	//
	// 复查与落库必须持有与 Register 相同的邮箱锁：并发绑定同一地址时两边都
	// 可能在对方写入前通过复查，邮箱非唯一索引也不会兜底。
	bindErr := common.WithKeyLocks(c.Request.Context(), []string{"register:email:" + strings.ToLower(email)}, registerIdentityLockTimeout, registerIdentityLockTTL, func() error {
		if model.IsEmailTakenByOther(email, user.Id) {
			return errRegistrationIdentityTaken
		}
		return user.Update(false)
	})
	if bindErr != nil {
		if errors.Is(bindErr, errRegistrationIdentityTaken) {
			common.ApiError(c, errors.New("该邮箱已被其他账户绑定或注册"))
			return
		}
		common.ApiError(c, bindErr)
		return
	}
	// 绑定成功即消费验证码：同一串码还用于注册，不消费就能在有效期内重放。
	common.DeleteKey(email, common.EmailVerificationPurpose)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

type topUpRequest struct {
	Key string `json:"key"`
}

var topUpLocks sync.Map
var topUpCreateLock sync.Mutex

type topUpTryLock struct {
	ch chan struct{}
}

func newTopUpTryLock() *topUpTryLock {
	return &topUpTryLock{ch: make(chan struct{}, 1)}
}

func (l *topUpTryLock) TryLock() bool {
	select {
	case l.ch <- struct{}{}:
		return true
	default:
		return false
	}
}

func (l *topUpTryLock) Unlock() {
	select {
	case <-l.ch:
	default:
	}
}

func getTopUpLock(userID int) *topUpTryLock {
	if v, ok := topUpLocks.Load(userID); ok {
		return v.(*topUpTryLock)
	}
	topUpCreateLock.Lock()
	defer topUpCreateLock.Unlock()
	if v, ok := topUpLocks.Load(userID); ok {
		return v.(*topUpTryLock)
	}
	l := newTopUpTryLock()
	topUpLocks.Store(userID, l)
	return l
}

func TopUp(c *gin.Context) {
	id := c.GetInt("id")
	lock := getTopUpLock(id)
	if !lock.TryLock() {
		common.ApiErrorI18n(c, i18n.MsgUserTopUpProcessing)
		return
	}
	defer lock.Unlock()
	req := topUpRequest{}
	err := c.ShouldBindJSON(&req)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	quota, err := model.Redeem(req.Key, id)
	if err != nil {
		if errors.Is(err, model.ErrRedeemFailed) {
			common.ApiErrorI18n(c, i18n.MsgRedeemFailed)
			return
		}
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    quota,
	})
}

type UpdateUserSettingRequest struct {
	QuotaWarningType                 string  `json:"notify_type"`
	QuotaWarningThreshold            float64 `json:"quota_warning_threshold"`
	WebhookUrl                       string  `json:"webhook_url,omitempty"`
	WebhookSecret                    string  `json:"webhook_secret,omitempty"`
	NotificationEmail                string  `json:"notification_email,omitempty"`
	BarkUrl                          string  `json:"bark_url,omitempty"`
	GotifyUrl                        string  `json:"gotify_url,omitempty"`
	GotifyToken                      string  `json:"gotify_token,omitempty"`
	GotifyPriority                   int     `json:"gotify_priority,omitempty"`
	UpstreamModelUpdateNotifyEnabled *bool   `json:"upstream_model_update_notify_enabled,omitempty"`
	AcceptUnsetModelRatioModel       bool    `json:"accept_unset_model_ratio_model"`
	RecordIpLog                      bool    `json:"record_ip_log"`
	RecordRequestContentLog          *bool   `json:"record_request_content_log,omitempty"`
	RecordResponseContentLog         *bool   `json:"record_response_content_log,omitempty"`
}

func UpdateUserSetting(c *gin.Context) {
	var req UpdateUserSettingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	// 验证预警类型
	if req.QuotaWarningType != dto.NotifyTypeEmail && req.QuotaWarningType != dto.NotifyTypeWebhook && req.QuotaWarningType != dto.NotifyTypeBark && req.QuotaWarningType != dto.NotifyTypeGotify {
		common.ApiErrorI18n(c, i18n.MsgSettingInvalidType)
		return
	}

	// 验证预警阈值
	if req.QuotaWarningThreshold <= 0 {
		common.ApiErrorI18n(c, i18n.MsgQuotaThresholdGtZero)
		return
	}

	// 如果是webhook类型,验证webhook地址
	if req.QuotaWarningType == dto.NotifyTypeWebhook {
		if req.WebhookUrl == "" {
			common.ApiErrorI18n(c, i18n.MsgSettingWebhookEmpty)
			return
		}
		// 验证URL格式
		if _, err := url.ParseRequestURI(req.WebhookUrl); err != nil {
			common.ApiErrorI18n(c, i18n.MsgSettingWebhookInvalid)
			return
		}
	}

	// 如果是邮件类型，验证邮箱地址
	if req.QuotaWarningType == dto.NotifyTypeEmail && req.NotificationEmail != "" {
		// 验证邮箱格式
		if !strings.Contains(req.NotificationEmail, "@") {
			common.ApiErrorI18n(c, i18n.MsgSettingEmailInvalid)
			return
		}
	}

	// 如果是Bark类型，验证Bark URL
	if req.QuotaWarningType == dto.NotifyTypeBark {
		if req.BarkUrl == "" {
			common.ApiErrorI18n(c, i18n.MsgSettingBarkUrlEmpty)
			return
		}
		// 验证URL格式
		if _, err := url.ParseRequestURI(req.BarkUrl); err != nil {
			common.ApiErrorI18n(c, i18n.MsgSettingBarkUrlInvalid)
			return
		}
		// 检查是否是HTTP或HTTPS
		if !strings.HasPrefix(req.BarkUrl, "https://") && !strings.HasPrefix(req.BarkUrl, "http://") {
			common.ApiErrorI18n(c, i18n.MsgSettingUrlMustHttp)
			return
		}
	}

	// 如果是Gotify类型，验证Gotify URL和Token
	if req.QuotaWarningType == dto.NotifyTypeGotify {
		if req.GotifyUrl == "" {
			common.ApiErrorI18n(c, i18n.MsgSettingGotifyUrlEmpty)
			return
		}
		if req.GotifyToken == "" {
			common.ApiErrorI18n(c, i18n.MsgSettingGotifyTokenEmpty)
			return
		}
		// 验证URL格式
		if _, err := url.ParseRequestURI(req.GotifyUrl); err != nil {
			common.ApiErrorI18n(c, i18n.MsgSettingGotifyUrlInvalid)
			return
		}
		// 检查是否是HTTP或HTTPS
		if !strings.HasPrefix(req.GotifyUrl, "https://") && !strings.HasPrefix(req.GotifyUrl, "http://") {
			common.ApiErrorI18n(c, i18n.MsgSettingUrlMustHttp)
			return
		}
	}

	userId := c.GetInt("id")
	user, err := model.GetUserById(userId, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	existingSettings := user.GetSetting()
	upstreamModelUpdateNotifyEnabled := existingSettings.UpstreamModelUpdateNotifyEnabled
	if user.Role >= common.RoleAdminUser && req.UpstreamModelUpdateNotifyEnabled != nil {
		upstreamModelUpdateNotifyEnabled = *req.UpstreamModelUpdateNotifyEnabled
	}

	settings := existingSettings
	settings.NotifyType = req.QuotaWarningType
	settings.QuotaWarningThreshold = req.QuotaWarningThreshold
	settings.UpstreamModelUpdateNotifyEnabled = upstreamModelUpdateNotifyEnabled
	settings.AcceptUnsetRatioModel = req.AcceptUnsetModelRatioModel
	settings.RecordIpLog = req.RecordIpLog
	if req.RecordRequestContentLog != nil {
		settings.RecordRequestContentLog = *req.RecordRequestContentLog
	}
	if req.RecordResponseContentLog != nil {
		settings.RecordResponseContentLog = *req.RecordResponseContentLog
	}
	settings.WebhookUrl = ""
	settings.BarkUrl = ""
	settings.NotificationEmail = ""
	settings.GotifyUrl = ""
	settings.GotifyToken = ""
	settings.GotifyPriority = 0

	// 如果是webhook类型,添加webhook相关设置
	if req.QuotaWarningType == dto.NotifyTypeWebhook {
		settings.WebhookUrl = req.WebhookUrl
		settings.WebhookSecret = req.WebhookSecret
	} else {
		settings.WebhookSecret = ""
	}

	// 如果提供了通知邮箱，添加到设置中
	if req.QuotaWarningType == dto.NotifyTypeEmail && req.NotificationEmail != "" {
		settings.NotificationEmail = req.NotificationEmail
	}

	// 如果是Bark类型，添加Bark URL到设置中
	if req.QuotaWarningType == dto.NotifyTypeBark {
		settings.BarkUrl = req.BarkUrl
	}

	// 如果是Gotify类型，添加Gotify配置到设置中
	if req.QuotaWarningType == dto.NotifyTypeGotify {
		settings.GotifyUrl = req.GotifyUrl
		settings.GotifyToken = req.GotifyToken
		// Gotify优先级范围0-10，超出范围则使用默认值5
		if req.GotifyPriority < 0 || req.GotifyPriority > 10 {
			settings.GotifyPriority = 5
		} else {
			settings.GotifyPriority = req.GotifyPriority
		}
	}

	// 只写 setting 列：整对象 Update 会把读到的旧 Status/Role 一并写回，
	// 管理员在两次读取之间禁用或降权用户时会被偏好保存覆盖。
	if err := user.UpdateSettingOnly(settings); err != nil {
		common.ApiErrorI18n(c, i18n.MsgUpdateFailed)
		return
	}

	common.ApiSuccessI18n(c, i18n.MsgSettingSaved, nil)
}
