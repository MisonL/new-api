package controller

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	passkeysvc "github.com/QuantumNous/new-api/service/passkey"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	"github.com/go-webauthn/webauthn/protocol"
	webauthnlib "github.com/go-webauthn/webauthn/webauthn"
)

func PasskeyRegisterBegin(c *gin.Context) {
	if !system_setting.GetPasskeySettings().Enabled {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "管理员未启用 Passkey 登录",
		})
		return
	}

	user, err := getSessionUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	if !requirePasskeyRegistrationVerification(c, user.Id) {
		return
	}

	credential, err := model.GetPasskeyByUserID(user.Id)
	if err != nil && !errors.Is(err, model.ErrPasskeyNotFound) {
		common.ApiError(c, err)
		return
	}
	if errors.Is(err, model.ErrPasskeyNotFound) {
		credential = nil
	}

	wa, err := passkeysvc.BuildWebAuthn(c.Request)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	waUser := passkeysvc.NewWebAuthnUser(user, credential)
	var options []webauthnlib.RegistrationOption
	if credential != nil {
		existing := credential.ToWebAuthnCredential()
		options = append(options, webauthnlib.WithExclusions([]protocol.CredentialDescriptor{existing.Descriptor()}))
	}

	creation, sessionData, err := wa.BeginRegistration(waUser, options...)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	if err := passkeysvc.SaveSessionData(c, passkeysvc.RegistrationSessionKey, sessionData); err != nil {
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"options": creation,
		},
	})
}

func PasskeyRegisterFinish(c *gin.Context) {
	if !system_setting.GetPasskeySettings().Enabled {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "管理员未启用 Passkey 登录",
		})
		return
	}

	user, err := getSessionUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	if !requirePasskeyRegistrationVerification(c, user.Id) {
		return
	}

	wa, err := passkeysvc.BuildWebAuthn(c.Request)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	credentialRecord, err := model.GetPasskeyByUserID(user.Id)
	if err != nil && !errors.Is(err, model.ErrPasskeyNotFound) {
		common.ApiError(c, err)
		return
	}
	if errors.Is(err, model.ErrPasskeyNotFound) {
		credentialRecord = nil
	}

	sessionData, err := passkeysvc.PopSessionData(c, passkeysvc.RegistrationSessionKey)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	waUser := passkeysvc.NewWebAuthnUser(user, credentialRecord)
	credential, err := wa.FinishRegistration(waUser, *sessionData, c.Request)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	passkeyCredential := model.NewPasskeyCredentialFromWebAuthn(user.Id, credential)
	if passkeyCredential == nil {
		common.ApiErrorMsg(c, "无法创建 Passkey 凭证")
		return
	}

	if err := model.UpsertPasskeyCredential(passkeyCredential); err != nil {
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Passkey 注册成功",
	})
}

func PasskeyDelete(c *gin.Context) {
	user, err := getSessionUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	if !requirePasskeyDeleteVerification(c, user.Id) {
		return
	}

	if err := model.DeletePasskeyByUserID(user.Id); err != nil {
		common.ApiError(c, err)
		return
	}
	// 删除凭证与递增会话世代放在一起：用户选择解绑 Passkey，通常是因为担心
	// 上一条路径被绕过。此前只删凭证、不吊销会话，已窃取的会话 Cookie 仍能
	// 继续访问，直到自然过期；与改密/重置的行为保持一致，解绑即吊销全部会话。
	if err := model.BumpUserSessionEpoch(user.Id); err != nil {
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Passkey 已解绑，其他设备上的登录已失效",
	})
}

// invalidateSessionsIfNoLoginMethodRemains 在用户已无任何登录方式（无密码、
// 无第三方绑定、Passkey 已被删除）时吊销其全部会话。此时配置里有密码的
// 用户不递增世代：管理员重置 Passkey 不应把其他设备上正常的密码登录一并踢掉。
func invalidateSessionsIfNoLoginMethodRemains(userId int) error {
	user, err := model.GetUserById(userId, true)
	if err != nil {
		return err
	}
	if hasAlternativeLoginMethod(user) {
		return nil
	}
	return model.BumpUserSessionEpoch(userId)
}

func hasAlternativeLoginMethod(user *model.User) bool {
	if strings.TrimSpace(user.Password) != "" ||
		user.Email != "" ||
		user.GitHubId != "" || user.DiscordId != "" || user.OidcId != "" ||
		user.WeChatId != "" || user.TelegramId != "" || user.LinuxDOId != "" {
		return true
	}
	// 自定义 OAuth 绑定存放在独立的 user_oauth_bindings 表里，不回写 user 行。
	// 漏掉它会把「只有自定义 OAuth 登录方式」的用户误判成无任何登录方式，
	// 重置 Passkey 时连带吊销其仍可用的 OAuth 会话。
	bindings, err := model.GetUserOAuthBindingsByUserId(user.Id)
	if err != nil {
		// 读失败时按「仍有登录方式」处理：无法确认的吊销会影响正常登录，
		// 而 Passkey 已删除本身已经生效。
		return true
	}
	return len(bindings) > 0
}

func PasskeyStatus(c *gin.Context) {
	user, err := getSessionUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	credential, err := model.GetPasskeyByUserID(user.Id)
	if errors.Is(err, model.ErrPasskeyNotFound) {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
			"data": gin.H{
				"enabled": false,
			},
		})
		return
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}

	data := gin.H{
		"enabled":      true,
		"last_used_at": credential.LastUsedAt,
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    data,
	})
}

func PasskeyLoginBegin(c *gin.Context) {
	if !system_setting.GetPasskeySettings().Enabled {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "管理员未启用 Passkey 登录",
		})
		return
	}

	wa, err := passkeysvc.BuildWebAuthn(c.Request)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	assertion, sessionData, err := wa.BeginDiscoverableLogin()
	if err != nil {
		common.ApiError(c, err)
		return
	}

	if err := passkeysvc.SaveSessionData(c, passkeysvc.LoginSessionKey, sessionData); err != nil {
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"options": assertion,
		},
	})
}

// passkeyCredentialIsCloned 报告本次认证的签名计数是否表明凭证可能被克隆。
//
// go-webauthn 在计数不递增（且两者非零）时只设置 CloneWarning，不返回错误；
// 平台型 passkey 常驻 0 计数的情况不会触发。调用方必须显式拒绝，否则一份
// 被复制出来的私钥可以无限次通过认证。
func passkeyCredentialIsCloned(credential *webauthnlib.Credential) bool {
	return credential != nil && credential.Authenticator.CloneWarning
}

func PasskeyLoginFinish(c *gin.Context) {
	if !system_setting.GetPasskeySettings().Enabled {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "管理员未启用 Passkey 登录",
		})
		return
	}

	wa, err := passkeysvc.BuildWebAuthn(c.Request)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	sessionData, err := passkeysvc.PopSessionData(c, passkeysvc.LoginSessionKey)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// 同一个挑战只能成功完成一次：旧 Cookie 里仍带着完整挑战，双零签名计数
	// 也不会触发克隆警告，不拦住就等于允许无限重放。
	if passkeysvc.SessionChallengeConsumed(c, sessionData.Challenge) {
		common.ApiErrorMsg(c, "该 Passkey 挑战已被使用，请重新发起登录")
		return
	}

	handler := func(rawID, userHandle []byte) (webauthnlib.User, error) {
		// 首先通过凭证ID查找用户
		credential, err := model.GetPasskeyByCredentialID(rawID)
		if err != nil {
			return nil, fmt.Errorf("未找到 Passkey 凭证: %w", err)
		}

		// 通过凭证获取用户
		user := &model.User{Id: credential.UserID}
		if err := user.FillUserById(); err != nil {
			return nil, fmt.Errorf("用户信息获取失败: %w", err)
		}

		if user.Status != common.UserStatusEnabled {
			return nil, errors.New("该用户已被禁用")
		}

		if len(userHandle) > 0 {
			userID, parseErr := strconv.Atoi(string(userHandle))
			if parseErr != nil {
				// 记录异常但继续验证，因为某些客户端可能使用非数字格式
				common.SysLog(fmt.Sprintf("PasskeyLogin: userHandle parse error for credential, length: %d", len(userHandle)))
			} else if userID != user.Id {
				return nil, errors.New("用户句柄与凭证不匹配")
			}
		}

		return passkeysvc.NewWebAuthnUser(user, credential), nil
	}

	waUser, credential, err := wa.FinishPasskeyLogin(handler, *sessionData, c.Request)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	userWrapper, ok := waUser.(*passkeysvc.WebAuthnUser)
	if !ok {
		common.ApiErrorMsg(c, "Passkey 登录状态异常")
		return
	}

	modelUser := userWrapper.ModelUser()
	if modelUser == nil {
		common.ApiErrorMsg(c, "Passkey 登录状态异常")
		return
	}

	if modelUser.Status != common.UserStatusEnabled {
		common.ApiErrorMsg(c, "该用户已被禁用")
		return
	}

	// 计数不递增意味着该凭证可能已被克隆（另一份私钥在被使用）。
	// 库只把这个信号放在 CloneWarning 里，不返回错误，必须由调用方拒绝。
	if passkeyCredentialIsCloned(credential) {
		common.SysLog(fmt.Sprintf("PasskeyLogin: clone warning for user %d credential %d", modelUser.Id, credential.ID))
		common.ApiErrorMsg(c, "Passkey 验证失败，请重新绑定")
		return
	}

	// 更新凭证信息
	updatedCredential := model.NewPasskeyCredentialFromWebAuthn(modelUser.Id, credential)
	if updatedCredential == nil {
		common.ApiErrorMsg(c, "Passkey 凭证更新失败")
		return
	}
	now := time.Now()
	updatedCredential.LastUsedAt = &now
	// 登录回写只更新本次已验证的那条凭证：验证期间若管理员已重置或用户已换绑，
	// 旧凭证不得被重新插回（UpsertPasskeyCredential 的「按 user_id 删了再插」
	// 会撤销那次重置）。
	if err := model.UpdatePasskeyCredentialUsage(updatedCredential); err != nil {
		common.ApiError(c, err)
		return
	}

	if err := passkeysvc.MarkSessionChallengeConsumed(c, sessionData.Challenge); err != nil {
		common.ApiError(c, err)
		return
	}
	setupLogin(modelUser, c)
	return
}

func AdminResetPasskey(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorMsg(c, "无效的用户 ID")
		return
	}

	user := &model.User{Id: id}
	if err := user.FillUserById(); err != nil {
		common.ApiError(c, err)
		return
	}

	// 检查目标用户权限。与 AdminDisable2FA 同一套判断：删除 Passkey 比禁用 2FA
	// 的后果更重（凭证可直接用于登录），因此不得对同级或更高级的用户下手。
	myRole := c.GetInt("role")
	if myRole <= user.Role && myRole != common.RoleRootUser {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "无权重置同级或更高级用户的 Passkey",
		})
		return
	}

	if _, err := model.GetPasskeyByUserID(user.Id); err != nil {
		if errors.Is(err, model.ErrPasskeyNotFound) {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "该用户尚未绑定 Passkey",
			})
			return
		}
		common.ApiError(c, err)
		return
	}

	if err := model.DeletePasskeyByUserID(user.Id); err != nil {
		common.ApiError(c, err)
		return
	}
	// 与 AdminDisable2FA 一致：凭证变更留审计记录（谁重置了谁）。
	model.RecordLogWithAdminInfo(user.Id, model.LogTypeManage,
		"管理员重置了用户的 Passkey",
		map[string]interface{}{
			"admin_id":       c.GetInt("id"),
			"admin_username": c.GetString("username"),
		})
	// 若目标用户没有任何仍可用的登录方式（无第三方绑定），递增会话世代，
	// 让已签发的会话立即失效，避免「重置了 Passkey 但旧会话照样能用」。
	if err := invalidateSessionsIfNoLoginMethodRemains(user.Id); err != nil {
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Passkey 已重置",
	})
}

func PasskeyVerifyBegin(c *gin.Context) {
	if !system_setting.GetPasskeySettings().Enabled {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "管理员未启用 Passkey 登录",
		})
		return
	}

	user, err := getSessionUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	credential, err := model.GetPasskeyByUserID(user.Id)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "该用户尚未绑定 Passkey",
		})
		return
	}

	wa, err := passkeysvc.BuildWebAuthn(c.Request)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	waUser := passkeysvc.NewWebAuthnUser(user, credential)
	assertion, sessionData, err := wa.BeginLogin(waUser)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	if err := passkeysvc.SaveSessionData(c, passkeysvc.VerifySessionKey, sessionData); err != nil {
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"options": assertion,
		},
	})
}

func PasskeyVerifyFinish(c *gin.Context) {
	if !system_setting.GetPasskeySettings().Enabled {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "管理员未启用 Passkey 登录",
		})
		return
	}

	user, err := getSessionUser(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	wa, err := passkeysvc.BuildWebAuthn(c.Request)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	credential, err := model.GetPasskeyByUserID(user.Id)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "该用户尚未绑定 Passkey",
		})
		return
	}

	sessionData, err := passkeysvc.PopSessionData(c, passkeysvc.VerifySessionKey)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// 与第一因素登录同一判据：已经成功完成过的挑战不能再用来刷新安全验证
	// 窗口。cookie store 的挑战由客户端持有，截获的旧 Cookie 里它仍完整。
	if passkeysvc.SessionChallengeConsumed(c, sessionData.Challenge) {
		common.ApiErrorMsg(c, "该 Passkey 挑战已被使用，请重新发起验证")
		return
	}

	waUser := passkeysvc.NewWebAuthnUser(user, credential)
	// FinishLogin 返回的凭证带着本次认证更新后的 SignCount / CloneWarning。
	// 之前丢弃了这个返回值、用旧的 credential 整行 upsert，导致 step-up 路径
	// 的计数器永不前进，后续的克隆检测失去基准。
	updatedCredential, err := wa.FinishLogin(waUser, *sessionData, c.Request)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if passkeyCredentialIsCloned(updatedCredential) {
		common.SysLog(fmt.Sprintf("PasskeyVerify: clone warning for user %d credential %d", user.Id, updatedCredential.ID))
		common.ApiErrorMsg(c, "Passkey 验证失败，请重新绑定")
		return
	}
	if persisted := model.NewPasskeyCredentialFromWebAuthn(user.Id, updatedCredential); persisted == nil {
		common.ApiErrorMsg(c, "Passkey 凭证更新失败")
		return
	} else {
		// 更新凭证的最后使用时间
		now := time.Now()
		persisted.LastUsedAt = &now
		if err := model.UpdatePasskeyCredentialUsage(persisted); err != nil {
			common.ApiError(c, err)
			return
		}
	}

	session := sessions.Default(c)
	// 验证成功即标记该挑战已消费：后续重放会在上面的检查处被拒绝。
	session.Set(passkeysvc.SessionConsumedMarkerKey(sessionData.Challenge), common.GetTimestamp())
	// Mark passkey as ready; /api/verify will convert this into the final secure verification session.
	session.Set(PasskeyReadySessionKey, time.Now().Unix())
	session.Delete(SecureVerificationSessionKey)
	session.Delete(secureVerificationMethodSessionKey)
	if err := session.Save(); err != nil {
		common.ApiError(c, fmt.Errorf("保存验证状态失败: %v", err))
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Passkey 验证成功",
	})
}

func getSessionUser(c *gin.Context) (*model.User, error) {
	session := sessions.Default(c)
	idRaw := session.Get("id")
	if idRaw == nil {
		return nil, errors.New("未登录")
	}
	id, ok := idRaw.(int)
	if !ok {
		return nil, errors.New("无效的会话信息")
	}
	user := &model.User{Id: id}
	if err := user.FillUserById(); err != nil {
		return nil, err
	}
	if user.Status != common.UserStatusEnabled {
		return nil, errSessionUserDisabled
	}
	// 密码登录只过了第一因素、还停在 2FA 挑战阶段时，服务端并没有签发正式
	// 会话；此时若允许这个中间态调用 Passkey 验证，就能用「密码 + 已绑定
	// Passkey」这一对因素完成 step-up，而真正的第二因素（TOTP）从未验证。
	// 挑战阶段只允许在 Verify2FALogin 里提交 2FA 验证码。
	if pendingID, ok := sessions.Default(c).Get(sessionKeyPendingUserID).(int); ok && pendingID == user.Id {
		return nil, errSessionAwaitingTwoFASecondFactor
	}
	// 与 authHelper 相同的会话世代判定：改密码后被吊销的会话不能继续
	// 注册/覆盖 Passkey，否则等于给旧会话留了绕过密码吊销的接管路径。
	if middleware.SessionRevokedByEpoch(session, user.SessionEpoch) {
		return nil, errSessionRevokedByPasswordChange
	}
	return user, nil
}

// requirePasskeyRegistrationVerification 决定一次 Passkey 注册是否放行。
//
// UpsertPasskeyCredential 是"替换"而不是"追加"：它先按 user_id 硬删再插入。
// 因此对已有凭证的账户，注册等同于换绑第二因子——与删除 Passkey 同级，必须
// 先通过 step-up。只有首次绑定（尚无凭证）才允许直接注册：此时没有可被
// 替换的凭证，浏览器侧的 Passkey 提示本身就是到场证明。
func requirePasskeyRegistrationVerification(c *gin.Context, userID int) bool {
	twoFA, err := model.GetTwoFAByUserId(userID)
	if err != nil {
		common.ApiError(c, err)
		return false
	}
	if twoFA != nil && twoFA.IsEnabled {
		return requireSecureVerificationMethod(c, secureVerificationMethod2FA)
	}

	_, err = model.GetPasskeyByUserID(userID)
	if err != nil {
		if errors.Is(err, model.ErrPasskeyNotFound) {
			// 首次绑定。
			return true
		}
		common.ApiError(c, err)
		return false
	}

	// 已有 Passkey 且未开 2FA：只能用现有 Passkey 完成 step-up。
	return requireSecureVerificationMethod(c, secureVerificationMethodPasskey)
}

func requirePasskeyDeleteVerification(c *gin.Context, userID int) bool {
	twoFA, err := model.GetTwoFAByUserId(userID)
	if err != nil {
		common.ApiError(c, err)
		return false
	}
	if twoFA != nil && twoFA.IsEnabled {
		return requireSecureVerificationMethod(c, secureVerificationMethod2FA)
	}

	_, err = model.GetPasskeyByUserID(userID)
	if err != nil {
		if errors.Is(err, model.ErrPasskeyNotFound) {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "该用户尚未绑定 Passkey",
			})
			return false
		}
		common.ApiError(c, err)
		return false
	}

	return requireSecureVerificationMethod(c, secureVerificationMethodPasskey)
}

func requireSecureVerificationMethod(c *gin.Context, method string) bool {
	session := sessions.Default(c)
	verifiedAt, ok := session.Get(SecureVerificationSessionKey).(int64)
	if !ok || time.Now().Unix()-verifiedAt >= SecureVerificationTimeout {
		session.Delete(SecureVerificationSessionKey)
		session.Delete(secureVerificationMethodSessionKey)
		_ = session.Save()
		common.ApiErrorMsg(c, "请先完成安全验证")
		return false
	}

	if verifiedMethod, ok := session.Get(secureVerificationMethodSessionKey).(string); !ok || verifiedMethod != method {
		common.ApiErrorMsg(c, "请先完成对应的安全验证")
		return false
	}

	return true
}
