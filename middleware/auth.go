package middleware

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func validUserInfo(username string, role int) bool {
	// check username is empty
	if strings.TrimSpace(username) == "" {
		return false
	}
	if !common.IsValidateRole(role) {
		return false
	}
	return true
}

func loadSessionUserIdentity(session sessions.Session) (*model.User, error) {
	idRaw := session.Get("id")
	if idRaw == nil {
		return nil, fmt.Errorf("session is missing user id")
	}
	id, ok := idRaw.(int)
	if !ok || id <= 0 {
		return nil, fmt.Errorf("session user id is invalid")
	}

	userCache, err := model.GetUserCache(id)
	if err == nil && userCache != nil && validUserInfo(userCache.Username, userCache.Role) {
		if sessionUserEpochStale(session, userCache.SessionEpoch) {
			return nil, errSessionRevoked
		}
		return &model.User{
			Id:           userCache.Id,
			Username:     userCache.Username,
			Role:         userCache.Role,
			Status:       userCache.Status,
			Group:        userCache.Group,
			SessionEpoch: userCache.SessionEpoch,
		}, nil
	}
	identity, err := model.GetUserIdentityById(id)
	if err != nil {
		return nil, err
	}
	if sessionUserEpochStale(session, identity.SessionEpoch) {
		return nil, errSessionRevoked
	}
	return identity, nil
}

// errSessionRevoked 表示会话签发的世代落后于用户当前世代：密码已经修改或
// 重置，这个 Cookie 即使还在有效期内也不得继续使用。
var errSessionRevoked = errors.New("session revoked by password change")

// sessionUserEpochStale 判断会话记录的世代是否落后于用户当前的会话世代。
// 密码修改/重置会递增世代，因此旧 Cookie 上记录的世代小于当前值即视为已
// 吊销。旧会话没有世代字段（上线前签发）按 0 处理；只要用户从未改过密码
// 世代仍是 0，就不误杀现有在线用户。
func sessionUserEpochStale(session sessions.Session, currentEpoch int64) bool {
	stored := int64(0)
	if raw, ok := session.Get(constant.SessionKeyIDEpoch).(int64); ok {
		stored = raw
	}
	return stored != currentEpoch
}

// SessionRevokedByEpoch 是给不走 authHelper 的会话路径（绑定回调、Passkey
// 自助操作等）复用的世代判定：它们直接读会话 id 再查库，必须用与 authHelper
// 相同的规则拒绝已吊销的会话，否则改密码后旧会话换一条路仍能接管账号。
func SessionRevokedByEpoch(session sessions.Session, currentEpoch int64) bool {
	return sessionUserEpochStale(session, currentEpoch)
}

func syncSessionUserIdentity(session sessions.Session, user *model.User) error {
	if user == nil {
		return fmt.Errorf("user is nil")
	}

	storedUsername, _ := session.Get("username").(string)
	storedRole, _ := session.Get("role").(int)
	storedStatus, _ := session.Get("status").(int)
	storedGroup, _ := session.Get("group").(string)

	if storedUsername == user.Username &&
		storedRole == user.Role &&
		storedStatus == user.Status &&
		storedGroup == user.Group {
		return nil
	}

	session.Set("id", user.Id)
	session.Set("username", user.Username)
	session.Set("role", user.Role)
	session.Set("status", user.Status)
	session.Set("group", user.Group)

	return session.Save()
}

func authHelper(c *gin.Context, minRole int) {
	session := sessions.Default(c)
	useAccessToken := false
	currentUsername := ""
	currentRole := 0
	currentID := 0
	currentStatus := 0
	currentGroup := ""

	if session.Get("username") == nil {
		// Check access token
		accessToken := c.Request.Header.Get("Authorization")
		if accessToken == "" {
			c.JSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"message": common.TranslateMessage(c, i18n.MsgAuthNotLoggedIn),
			})
			c.Abort()
			return
		}
		user, authErr := model.ValidateAccessToken(accessToken)
		if authErr != nil {
			if errors.Is(authErr, model.ErrDatabase) {
				common.SysLog("ValidateAccessToken database error: " + authErr.Error())
				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"message": common.TranslateMessage(c, i18n.MsgDatabaseError),
				})
			} else {
				c.JSON(http.StatusOK, gin.H{
					"success": false,
					"message": common.TranslateMessage(c, i18n.MsgAuthAccessTokenInvalid),
				})
			}
			c.Abort()
			return
		}
		if user != nil && user.Username != "" {
			if !validUserInfo(user.Username, user.Role) {
				c.JSON(http.StatusOK, gin.H{
					"success": false,
					"message": common.TranslateMessage(c, i18n.MsgAuthUserInfoInvalid),
				})
				c.Abort()
				return
			}
			// Token is valid
			currentUsername = user.Username
			currentRole = user.Role
			currentID = user.Id
			currentStatus = user.Status
			currentGroup = user.Group
			useAccessToken = true
		} else {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": common.TranslateMessage(c, i18n.MsgAuthAccessTokenInvalid),
			})
			c.Abort()
			return
		}
	} else {
		user, err := loadSessionUserIdentity(session)
		if err != nil {
			if errors.Is(err, errSessionRevoked) {
				// 会话已吊销：清掉会话并让浏览器丢弃这个 Cookie，避免之后每个
				// 请求继续携带它，也让前端能识别"需要重新登录"。
				session.Clear()
				opts := SessionCookieOptions(RequestIsHTTPS(c))
				opts.MaxAge = -1
				session.Options(opts)
				if saveErr := session.Save(); saveErr != nil {
					logger.LogInfo(c, "failed to expire revoked session cookie: "+saveErr.Error())
				}
			}
			c.JSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"message": "无权进行此操作，会话信息无效",
			})
			c.Abort()
			return
		}
		if err := syncSessionUserIdentity(session, user); err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"message": "无权进行此操作，会话刷新失败",
			})
			c.Abort()
			return
		}
		currentUsername = user.Username
		currentRole = user.Role
		currentID = user.Id
		currentStatus = user.Status
		currentGroup = user.Group
	}
	// get header New-Api-User
	apiUserIdStr := c.Request.Header.Get("New-Api-User")
	if apiUserIdStr == "" {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"message": common.TranslateMessage(c, i18n.MsgAuthUserIdNotProvided),
		})
		c.Abort()
		return
	}
	apiUserId, err := strconv.Atoi(apiUserIdStr)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"message": common.TranslateMessage(c, i18n.MsgAuthUserIdFormatError),
		})
		c.Abort()
		return

	}
	if currentID != apiUserId {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"message": common.TranslateMessage(c, i18n.MsgAuthUserIdMismatch),
		})
		c.Abort()
		return
	}
	if currentStatus == common.UserStatusDisabled {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": common.TranslateMessage(c, i18n.MsgAuthUserBanned),
		})
		c.Abort()
		return
	}
	if currentRole < minRole {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": common.TranslateMessage(c, i18n.MsgAuthInsufficientPrivilege),
		})
		c.Abort()
		return
	}
	if !validUserInfo(currentUsername, currentRole) {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": common.TranslateMessage(c, i18n.MsgAuthUserInfoInvalid),
		})
		c.Abort()
		return
	}
	// 防止不同newapi版本冲突，导致数据不通用
	c.Header("Auth-Version", "864b7076dbcd0a3c01b5520316720ebf")
	c.Set("username", currentUsername)
	c.Set("role", currentRole)
	c.Set("id", currentID)
	c.Set("group", currentGroup)
	c.Set("user_group", currentGroup)
	c.Set("use_access_token", useAccessToken)

	c.Next()
}

func TryUserAuth() func(c *gin.Context) {
	return func(c *gin.Context) {
		// 与 TokenOrUserAuth 同理：会话里的身份只是登录时的快照，禁用必须即时
		// 生效。这里挂的接口本身是公开的（/api/pricing 等），所以身份无效时不
		// 中断请求，只是不再把 id 交给后续 handler，按未登录处理。
		session := sessions.Default(c)
		if id := session.Get("id"); id != nil {
			if userID, ok := id.(int); ok && userID > 0 {
				user, err := loadSessionUserIdentity(session)
				if err == nil && user != nil && user.Status == common.UserStatusEnabled {
					c.Set("id", userID)
				}
			}
		}
		c.Next()
	}
}

func UserAuth() func(c *gin.Context) {
	return func(c *gin.Context) {
		authHelper(c, common.RoleCommonUser)
	}
}

func AdminAuth() func(c *gin.Context) {
	return func(c *gin.Context) {
		authHelper(c, common.RoleAdminUser)
	}
}

func RootAuth() func(c *gin.Context) {
	return func(c *gin.Context) {
		authHelper(c, common.RoleRootUser)
	}
}

func WssAuth(c *gin.Context) {

}

// TokenOrUserAuth allows either session-based user auth or API token auth.
// Used for endpoints that need to be accessible from both the dashboard and API clients.
func TokenOrUserAuth() func(c *gin.Context) {
	return func(c *gin.Context) {
		// Try session auth first (dashboard users). 会话里的 status 只是登录时的
		// 快照：管理员禁用用户后，只要该用户不再触发 UserAuth 路径刷新会话，
		// 快照会一直停在 enabled。这里必须回读用户身份，禁用即时生效。
		session := sessions.Default(c)
		if id := session.Get("id"); id != nil {
			if userID, ok := id.(int); ok && userID > 0 {
				user, err := loadSessionUserIdentity(session)
				if err == nil && user != nil && user.Status == common.UserStatusEnabled {
					c.Set("id", userID)
					c.Next()
					return
				}
			}
		}
		// Fall back to token auth (API clients). TokenAuth 自身会再检查用户状态，
		// 因此禁用用户的会话不会因为落到这里而被放行。
		TokenAuth()(c)
	}
}

// TokenAuthReadOnly 宽松版本的令牌认证中间件，用于只读查询接口。
// 只验证令牌 key 是否存在，不检查令牌状态、过期时间和额度。
// 即使令牌已过期、已耗尽或已禁用，也允许访问。
// 仍然检查用户是否被封禁，以及令牌的 IP 白名单。
func TokenAuthReadOnly() func(c *gin.Context) {
	return func(c *gin.Context) {
		key := c.Request.Header.Get("Authorization")
		if key == "" {
			c.JSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"message": common.TranslateMessage(c, i18n.MsgTokenNotProvided),
			})
			c.Abort()
			return
		}
		if strings.HasPrefix(key, "Bearer ") || strings.HasPrefix(key, "bearer ") {
			key = strings.TrimSpace(key[7:])
		}
		key = strings.TrimPrefix(key, "sk-")
		// 只取第一个 "-" 之前的部分。Split 会把整个头拆成切片：Authorization
		// 头上限可达 1MB，超大头部为取首段白白放大分配。
		if idx := strings.IndexByte(key, '-'); idx >= 0 {
			key = key[:idx]
		}

		token, err := model.GetTokenByKey(key, false)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				c.JSON(http.StatusUnauthorized, gin.H{
					"success": false,
					"message": common.TranslateMessage(c, i18n.MsgTokenInvalid),
				})
			} else {
				common.SysLog("TokenAuthReadOnly GetTokenByKey database error: " + err.Error())
				c.JSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"message": common.TranslateMessage(c, i18n.MsgDatabaseError),
				})
			}
			c.Abort()
			return
		}
		// 只读不改变「谁能用这把 key」：IP 白名单是令牌的访问边界，跳过它
		// 等于让受限 key 从任意地址读取用量与日志。状态与额度白名单不在这里
		// 校验（只读接口不消耗额度），IP 必须校验。
		if abortIfTokenIPRestricted(c, token) {
			return
		}

		userCache, err := model.GetUserCache(token.UserId)
		if err != nil {
			common.SysLog(fmt.Sprintf("TokenAuthReadOnly GetUserCache error for user %d: %v", token.UserId, err))
			c.JSON(http.StatusInternalServerError, gin.H{
				"success": false,
				"message": common.TranslateMessage(c, i18n.MsgDatabaseError),
			})
			c.Abort()
			return
		}
		if userCache.Status != common.UserStatusEnabled {
			c.JSON(http.StatusForbidden, gin.H{
				"success": false,
				"message": common.TranslateMessage(c, i18n.MsgAuthUserBanned),
			})
			c.Abort()
			return
		}

		c.Set("id", token.UserId)
		c.Set("token_id", token.Id)
		c.Set("token_key", token.Key)
		c.Next()
	}
}

// abortIfTokenIPRestricted 在令牌配置了 IP 白名单而客户端不在名单内时写出
// 拒绝并中止请求。只读鉴权与完整鉴权共用同一判定，避免两者对「谁能用这把
// key」给出不同答案。
func abortIfTokenIPRestricted(c *gin.Context, token *model.Token) bool {
	allowIps := token.GetIpLimits()
	if len(allowIps) == 0 {
		return false
	}
	clientIp := c.ClientIP()
	ip := net.ParseIP(clientIp)
	if ip == nil {
		abortWithOpenAiMessage(c, http.StatusForbidden, "无法解析客户端 IP 地址")
		return true
	}
	if !common.IsIpInCIDRList(ip, allowIps) {
		abortWithOpenAiMessage(c, http.StatusForbidden, "您的 IP 不在令牌允许访问的列表中", types.ErrorCodeAccessDenied)
		return true
	}
	return false
}

func TokenAuth() func(c *gin.Context) {
	return func(c *gin.Context) {
		// 先检测是否为ws
		if c.Request.Header.Get("Sec-WebSocket-Protocol") != "" {
			// Sec-WebSocket-Protocol: realtime, openai-insecure-api-key.sk-xxx, openai-beta.realtime-v1
			// read sk from Sec-WebSocket-Protocol
			key := c.Request.Header.Get("Sec-WebSocket-Protocol")
			parts := strings.Split(key, ",")
			for _, part := range parts {
				part = strings.TrimSpace(part)
				if strings.HasPrefix(part, "openai-insecure-api-key") {
					key = strings.TrimPrefix(part, "openai-insecure-api-key.")
					break
				}
			}
			c.Request.Header.Set("Authorization", "Bearer "+key)
		}
		// 检查 path 包含 /v1/messages 或 /v1/models，或为 CCR worker 端点：
		// Claude Code 用 Anthropic 风格的 x-api-key 调 /v1/code/sessions/*/worker/*。
		path := c.Request.URL.Path
		if strings.Contains(path, "/v1/messages") || strings.Contains(path, "/v1/models") ||
			(strings.Contains(path, "/v1/code/sessions/") && strings.Contains(path, "/worker/")) {
			anthropicKey := c.Request.Header.Get("x-api-key")
			if anthropicKey != "" {
				c.Request.Header.Set("Authorization", "Bearer "+anthropicKey)
			}
		}
		// gemini api 从query中获取key
		if strings.HasPrefix(c.Request.URL.Path, "/v1beta/models") ||
			strings.HasPrefix(c.Request.URL.Path, "/v1beta/openai/models") ||
			strings.HasPrefix(c.Request.URL.Path, "/v1/models/") {
			skKey := c.Query("key")
			if skKey != "" {
				c.Request.Header.Set("Authorization", "Bearer "+skKey)
			}
			// 从x-goog-api-key header中获取key
			xGoogKey := c.Request.Header.Get("x-goog-api-key")
			if xGoogKey != "" {
				c.Request.Header.Set("Authorization", "Bearer "+xGoogKey)
			}
		}
		key := c.Request.Header.Get("Authorization")
		parts := []string{}
		if strings.HasPrefix(key, "Bearer ") || strings.HasPrefix(key, "bearer ") {
			key = strings.TrimSpace(key[7:])
		}
		if key == "" || key == "midjourney-proxy" {
			key = c.Request.Header.Get("mj-api-secret")
			if strings.HasPrefix(key, "Bearer ") || strings.HasPrefix(key, "bearer ") {
				key = strings.TrimSpace(key[7:])
			}
			key, parts = splitTokenKey(key)
		} else {
			key, parts = splitTokenKey(key)
		}
		token, err := model.ValidateUserToken(key)
		if token != nil {
			id := c.GetInt("id")
			if id == 0 {
				c.Set("id", token.UserId)
			}
		}
		if err != nil {
			if errors.Is(err, model.ErrDatabase) {
				common.SysLog("TokenAuth ValidateUserToken database error: " + err.Error())
				abortWithOpenAiMessage(c, http.StatusInternalServerError,
					common.TranslateMessage(c, i18n.MsgDatabaseError))
			} else {
				abortWithOpenAiMessage(c, http.StatusUnauthorized,
					common.TranslateMessage(c, i18n.MsgTokenInvalid))
			}
			return
		}

		allowIps := token.GetIpLimits()
		if len(allowIps) > 0 {
			clientIp := c.ClientIP()
			logger.LogDebug(c, "Token has IP restrictions, checking client IP %s", clientIp)
			ip := net.ParseIP(clientIp)
			if ip == nil {
				abortWithOpenAiMessage(c, http.StatusForbidden, "无法解析客户端 IP 地址")
				return
			}
			if common.IsIpInCIDRList(ip, allowIps) == false {
				abortWithOpenAiMessage(c, http.StatusForbidden, "您的 IP 不在令牌允许访问的列表中", types.ErrorCodeAccessDenied)
				return
			}
			logger.LogDebug(c, "Client IP %s passed the token IP restrictions check", clientIp)
		}

		userCache, err := model.GetUserCache(token.UserId)
		if err != nil {
			common.SysLog(fmt.Sprintf("TokenAuth GetUserCache error for user %d: %v", token.UserId, err))
			abortWithOpenAiMessage(c, http.StatusInternalServerError,
				common.TranslateMessage(c, i18n.MsgDatabaseError))
			return
		}
		userEnabled := userCache.Status == common.UserStatusEnabled
		if !userEnabled {
			abortWithOpenAiMessage(c, http.StatusForbidden, common.TranslateMessage(c, i18n.MsgAuthUserBanned))
			return
		}

		userCache.WriteContext(c)

		userGroup := userCache.Group
		tokenGroup := strings.TrimSpace(token.Group)
		if common.IsAutoGroup(tokenGroup) {
			tokenGroup = "auto"
		}
		if tokenGroup != "" {
			// check common.UserUsableGroups[userGroup]
			if _, ok := service.GetUserUsableGroups(userGroup)[tokenGroup]; !ok {
				abortWithOpenAiMessage(c, http.StatusForbidden, fmt.Sprintf("无权访问 %s 分组", tokenGroup))
				return
			}
			// check group in common.GroupRatio
			if !ratio_setting.ContainsGroupRatio(tokenGroup) {
				if !common.IsAutoGroup(tokenGroup) {
					abortWithOpenAiMessage(c, http.StatusForbidden, fmt.Sprintf("分组 %s 已被弃用", tokenGroup))
					return
				}
			}
			userGroup = tokenGroup
		}
		common.SetContextKey(c, constant.ContextKeyUsingGroup, userGroup)

		err = SetupContextForToken(c, token, parts...)
		if err != nil {
			return
		}
		c.Next()
	}
}

// splitTokenKey 解析 "sk-<key>[-<specific_channel_id>]"：返回 key 与至多两段，
// 第二段供管理员指定渠道（SetupContextForToken 用 parts[1]）。手写 IndexByte
// 而不是 strings.Split：Authorization 头可达 1MB，只需前两段即可。
func splitTokenKey(raw string) (string, []string) {
	key := strings.TrimPrefix(raw, "sk-")
	first := strings.IndexByte(key, '-')
	if first < 0 {
		return key, []string{key}
	}
	rest := key[first+1:]
	if second := strings.IndexByte(rest, '-'); second >= 0 {
		rest = rest[:second]
	}
	return key[:first], []string{key[:first], rest}
}

func SetupContextForToken(c *gin.Context, token *model.Token, parts ...string) error {
	if token == nil {
		return fmt.Errorf("token is nil")
	}
	c.Set("id", token.UserId)
	c.Set("token_id", token.Id)
	c.Set("token_key", token.Key)
	c.Set("token_name", token.Name)
	c.Set("token_unlimited_quota", token.UnlimitedQuota)
	if !token.UnlimitedQuota {
		c.Set("token_quota", token.RemainQuota)
	}
	if token.ModelLimitsEnabled {
		c.Set("token_model_limit_enabled", true)
		c.Set("token_model_limit", token.GetModelLimitsMap())
	} else {
		c.Set("token_model_limit_enabled", false)
	}
	tokenGroup := strings.TrimSpace(token.Group)
	if common.IsAutoGroup(tokenGroup) {
		tokenGroup = "auto"
	}
	common.SetContextKey(c, constant.ContextKeyTokenGroup, tokenGroup)
	common.SetContextKey(c, constant.ContextKeyTokenCrossGroupRetry, token.CrossGroupRetry)
	if len(parts) > 1 {
		if model.IsAdmin(token.UserId) {
			c.Set("specific_channel_id", parts[1])
		} else {
			c.Header("specific_channel_version", "701e3ae1dc3f7975556d354e0675168d004891c8")
			abortWithOpenAiMessage(c, http.StatusForbidden, "普通用户不支持指定渠道")
			return fmt.Errorf("普通用户不支持指定渠道")
		}
	}
	return nil
}
