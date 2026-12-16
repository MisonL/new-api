package controller

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/console_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

type customOAuthStatusInfo struct {
	Id                        int    `json:"id"`
	Name                      string `json:"name"`
	Slug                      string `json:"slug"`
	Icon                      string `json:"icon"`
	Kind                      string `json:"kind"`
	ClientId                  string `json:"client_id"`
	AuthorizationEndpoint     string `json:"authorization_endpoint"`
	Scopes                    string `json:"scopes"`
	JWTSource                 string `json:"jwt_source"`
	JWTIdentityMode           string `json:"jwt_identity_mode"`
	JWTAcquireMode            string `json:"jwt_acquire_mode"`
	AuthorizationServiceField string `json:"authorization_service_field"`
	BrowserLoginSupported     bool   `json:"browser_login_supported"`
}

const (
	customOAuthStatusCacheTTL     = 5 * time.Minute
	customOAuthStatusQueryTimeout = 300 * time.Millisecond
)

var customOAuthStatusCache = struct {
	sync.RWMutex
	expiresAt            time.Time
	payload              []customOAuthStatusInfo
	refreshing           bool
	refreshingGeneration uint64
	generation           uint64
}{
	payload: make([]customOAuthStatusInfo, 0),
}

func invalidateCustomOAuthStatusCache() {
	customOAuthStatusCache.Lock()
	customOAuthStatusCache.expiresAt = time.Time{}
	customOAuthStatusCache.payload = make([]customOAuthStatusInfo, 0)
	customOAuthStatusCache.refreshing = false
	customOAuthStatusCache.refreshingGeneration = 0
	customOAuthStatusCache.generation++
	customOAuthStatusCache.Unlock()
}

func loadCustomOAuthStatusPayload(now time.Time, stale []customOAuthStatusInfo) []customOAuthStatusInfo {
	ctx, cancel := context.WithTimeout(context.Background(), customOAuthStatusQueryTimeout)
	defer cancel()

	type queryResult struct {
		providers []*model.CustomOAuthProvider
		err       error
	}
	resultCh := make(chan queryResult, 1)
	go func() {
		customProviders, err := model.GetEnabledCustomOAuthProvidersForStatusContext(ctx)
		resultCh <- queryResult{providers: customProviders, err: err}
	}()

	var result queryResult
	select {
	case result = <-resultCh:
	case <-ctx.Done():
		common.SysError("failed to load enabled custom auth providers for status payload: " + ctx.Err().Error())
		return stale
	}
	if result.err != nil {
		common.SysError("failed to load enabled custom auth providers for status payload: " + result.err.Error())
		return stale
	}
	customProviders := result.providers

	providersInfo := make([]customOAuthStatusInfo, 0, len(customProviders))
	for _, config := range customProviders {
		sanitized := *config
		model.NormalizeCustomOAuthProviderForRead(&sanitized)

		jwtSource := sanitized.JWTSource
		if sanitized.IsJWTDirect() && strings.TrimSpace(jwtSource) == "" {
			jwtSource = model.CustomJWTSourceQuery
		}
		jwtIdentityMode := sanitized.JWTIdentityMode
		if sanitized.IsJWTDirect() && strings.TrimSpace(jwtIdentityMode) == "" {
			jwtIdentityMode = model.CustomJWTIdentityModeClaims
		}
		jwtAcquireMode := sanitized.JWTAcquireMode
		if sanitized.IsJWTDirect() && strings.TrimSpace(jwtAcquireMode) == "" {
			jwtAcquireMode = model.CustomJWTAcquireModeDirectToken
		}
		authorizationServiceField := sanitized.AuthorizationServiceField
		if sanitized.IsJWTDirect() && strings.TrimSpace(authorizationServiceField) == "" {
			authorizationServiceField = "service"
		}
		providersInfo = append(providersInfo, customOAuthStatusInfo{
			Id:                        sanitized.Id,
			Name:                      sanitized.Name,
			Slug:                      sanitized.Slug,
			Icon:                      sanitized.Icon,
			Kind:                      sanitized.GetKind(),
			ClientId:                  sanitized.ClientId,
			AuthorizationEndpoint:     sanitized.AuthorizationEndpoint,
			Scopes:                    sanitized.Scopes,
			JWTSource:                 jwtSource,
			JWTIdentityMode:           jwtIdentityMode,
			JWTAcquireMode:            jwtAcquireMode,
			AuthorizationServiceField: authorizationServiceField,
			BrowserLoginSupported:     sanitized.SupportsBrowserLogin(),
		})
	}
	return providersInfo
}

func refreshCustomOAuthStatusPayload(stale []customOAuthStatusInfo, generation uint64) {
	now := time.Now()
	providersInfo := loadCustomOAuthStatusPayload(now, stale)
	customOAuthStatusCache.Lock()
	defer customOAuthStatusCache.Unlock()
	if customOAuthStatusCache.generation != generation {
		if customOAuthStatusCache.refreshing && customOAuthStatusCache.refreshingGeneration == generation {
			customOAuthStatusCache.refreshing = false
			customOAuthStatusCache.refreshingGeneration = 0
		}
		return
	}
	customOAuthStatusCache.payload = append([]customOAuthStatusInfo(nil), providersInfo...)
	customOAuthStatusCache.expiresAt = now.Add(customOAuthStatusCacheTTL)
	customOAuthStatusCache.refreshing = false
	customOAuthStatusCache.refreshingGeneration = 0
}

func getCustomOAuthStatusPayload() []customOAuthStatusInfo {
	now := time.Now()
	customOAuthStatusCache.RLock()
	if now.Before(customOAuthStatusCache.expiresAt) {
		cached := append([]customOAuthStatusInfo(nil), customOAuthStatusCache.payload...)
		customOAuthStatusCache.RUnlock()
		return cached
	}
	stale := append([]customOAuthStatusInfo(nil), customOAuthStatusCache.payload...)
	refreshing := customOAuthStatusCache.refreshing
	customOAuthStatusCache.RUnlock()
	if len(stale) > 0 && refreshing {
		return stale
	}

	customOAuthStatusCache.Lock()
	defer customOAuthStatusCache.Unlock()

	now = time.Now()
	if now.Before(customOAuthStatusCache.expiresAt) {
		return append([]customOAuthStatusInfo(nil), customOAuthStatusCache.payload...)
	}
	stale = append([]customOAuthStatusInfo(nil), customOAuthStatusCache.payload...)
	if len(stale) > 0 {
		if !customOAuthStatusCache.refreshing {
			customOAuthStatusCache.refreshing = true
			customOAuthStatusCache.refreshingGeneration = customOAuthStatusCache.generation
			go refreshCustomOAuthStatusPayload(stale, customOAuthStatusCache.refreshingGeneration)
		}
		return stale
	}
	if customOAuthStatusCache.refreshing {
		return stale
	}

	customOAuthStatusCache.refreshing = true
	customOAuthStatusCache.refreshingGeneration = customOAuthStatusCache.generation
	providersInfo := loadCustomOAuthStatusPayload(now, stale)
	customOAuthStatusCache.payload = append([]customOAuthStatusInfo(nil), providersInfo...)
	customOAuthStatusCache.expiresAt = now.Add(customOAuthStatusCacheTTL)
	customOAuthStatusCache.refreshing = false
	customOAuthStatusCache.refreshingGeneration = 0
	return providersInfo
}

func TestStatus(c *gin.Context) {
	err := model.PingDB()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success": false,
			"message": "数据库连接失败",
		})
		return
	}
	// 获取HTTP统计信息
	httpStats := middleware.GetStats()
	c.JSON(http.StatusOK, gin.H{
		"success":    true,
		"message":    "Server is running",
		"http_stats": httpStats,
	})
	return
}

func GetStatus(c *gin.Context) {
	if token := strings.TrimSpace(os.Getenv(common.DesktopInstanceTokenEnv)); token != "" {
		c.Header("X-New-Api-Desktop-Instance", token)
	}
	serverAddress := resolveServerAddressForRequest(c.Request)
	cs := console_setting.ConsoleSettingSnapshot()
	customProviders := getCustomOAuthStatusPayload()
	generalSettings := operation_setting.GetGeneralSettingSnapshot()
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()

	passkeySetting := system_setting.GetPasskeySettingsForServerAddress(serverAddress)
	legalSetting := system_setting.LegalSettingsSnapshot()

	data := gin.H{
		"version":                     common.Version,
		"start_time":                  common.StartTime,
		"email_verification":          common.EmailVerificationEnabled,
		"github_oauth":                common.GitHubOAuthEnabled,
		"github_client_id":            common.GitHubClientId,
		"discord_oauth":               system_setting.DiscordSettingsSnapshot().Enabled,
		"discord_client_id":           system_setting.DiscordSettingsSnapshot().ClientId,
		"linuxdo_oauth":               common.LinuxDOOAuthEnabled,
		"linuxdo_client_id":           common.LinuxDOClientId,
		"linuxdo_minimum_trust_level": common.LinuxDOMinimumTrustLevel,
		"telegram_oauth":              common.TelegramOAuthEnabled,
		"telegram_bot_name":           common.TelegramBotName,
		"theme":                       system_setting.ThemeSettingsSnapshot().Frontend,
		"system_name":                 common.SystemName,
		"logo":                        common.Logo,
		"footer_html":                 common.Footer,
		"wechat_qrcode":               common.WeChatAccountQRCodeImageURL,
		"wechat_login":                common.WeChatAuthEnabled,
		"server_address":              serverAddress,
		"turnstile_check":             common.TurnstileCheckEnabled,
		"turnstile_site_key":          common.TurnstileSiteKey,
		"top_up_link":                 common.TopUpLink,
		"docs_link":                   generalSettings.DocsLink,
		"quota_per_unit":              common.QuotaPerUnit,
		// 兼容旧前端：保留 display_in_currency，同时提供新的 quota_display_type
		"display_in_currency":           generalSettings.QuotaDisplayType != operation_setting.QuotaDisplayTypeTokens,
		"quota_display_type":            generalSettings.QuotaDisplayType,
		"custom_currency_symbol":        generalSettings.CustomCurrencySymbol,
		"custom_currency_exchange_rate": generalSettings.CustomCurrencyExchangeRate,
		"enable_batch_update":           common.BatchUpdateEnabled,
		"enable_drawing":                common.DrawingEnabled,
		"enable_task":                   common.TaskEnabled,
		"enable_data_export":            common.DataExportEnabled.Load(),
		"data_export_default_time":      common.DataExportDefaultTime,
		"default_collapse_sidebar":      common.DefaultCollapseSidebar,
		"mj_notify_enabled":             setting.MjNotifyEnabled,
		"chats":                         setting.ChatsSnapshot(),
		"demo_site_enabled":             operation_setting.DemoSiteEnabled,
		"self_use_mode_enabled":         operation_setting.SelfUseModeEnabled,
		"register_enabled":              common.RegisterEnabled,
		"password_register_enabled":     common.PasswordRegisterEnabled,
		"default_use_auto_group":        setting.DefaultUseAutoGroup,

		"usd_exchange_rate": operation_setting.USDExchangeRate,
		"price":             operation_setting.Price,
		"stripe_unit_price": setting.StripeUnitPrice,

		// 面板启用开关
		"api_info_enabled":      cs.ApiInfoEnabled,
		"uptime_kuma_enabled":   cs.UptimeKumaEnabled,
		"announcements_enabled": cs.AnnouncementsEnabled,
		"faq_enabled":           cs.FAQEnabled,

		// 性能指标面板跟随管理端开关：关闭时前端隐藏入口，读接口同时拒绝。
		"perf_metrics_enabled": perf_metrics_setting.GetSetting().Enabled,

		// 模块管理配置
		"HeaderNavModules":    common.OptionMap["HeaderNavModules"],
		"SidebarModulesAdmin": common.OptionMap["SidebarModulesAdmin"],

		"oidc_enabled":                system_setting.OIDCSettingsSnapshot().Enabled,
		"oidc_client_id":              system_setting.OIDCSettingsSnapshot().ClientId,
		"oidc_authorization_endpoint": system_setting.OIDCSettingsSnapshot().AuthorizationEndpoint,
		"passkey_login":               passkeySetting.Enabled,
		"passkey_display_name":        passkeySetting.RPDisplayName,
		"passkey_rp_id":               passkeySetting.RPID,
		"passkey_origins":             passkeySetting.Origins,
		"passkey_allow_insecure":      passkeySetting.AllowInsecureOrigin,
		"passkey_user_verification":   passkeySetting.UserVerification,
		"passkey_attachment":          passkeySetting.AttachmentPreference,
		"setup":                       constant.Setup,
		"user_agreement_enabled":      legalSetting.UserAgreement != "",
		"privacy_policy_enabled":      legalSetting.PrivacyPolicy != "",
		"checkin_enabled":             operation_setting.CheckinSettingSnapshot().Enabled,
	}

	// 根据启用状态注入可选内容
	if cs.ApiInfoEnabled {
		data["api_info"] = console_setting.GetApiInfo()
	}
	if cs.AnnouncementsEnabled {
		data["announcements"] = console_setting.GetAnnouncements()
	}
	if cs.FAQEnabled {
		data["faq"] = console_setting.GetFAQ()
	}

	// Add enabled custom auth providers
	if len(customProviders) > 0 {
		data["custom_oauth_providers"] = customProviders
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    data,
	})
	return
}

func GetNotice(c *gin.Context) {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    common.OptionMap["Notice"],
	})
	return
}

func GetAbout(c *gin.Context) {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    common.OptionMap["About"],
	})
	return
}

func GetUserAgreement(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    system_setting.LegalSettingsSnapshot().UserAgreement,
	})
	return
}

func GetPrivacyPolicy(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    system_setting.LegalSettingsSnapshot().PrivacyPolicy,
	})
	return
}

func GetMidjourney(c *gin.Context) {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    common.OptionMap["Midjourney"],
	})
	return
}

func GetHomePageContent(c *gin.Context) {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    common.OptionMap["HomePageContent"],
	})
	return
}

func SendEmailVerification(c *gin.Context) {
	email := c.Query("email")
	if err := common.Validate.Var(email, "required,email"); err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "无效的参数",
		})
		return
	}
	parts := strings.Split(email, "@")
	if len(parts) != 2 {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "无效的邮箱地址",
		})
		return
	}
	localPart := parts[0]
	domainPart := parts[1]
	if common.EmailDomainRestrictionEnabled {
		allowed := false
		for _, domain := range common.EmailDomainWhitelistSnapshot() {
			if domainPart == domain {
				allowed = true
				break
			}
		}
		if !allowed {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "The administrator has enabled the email domain name whitelist, and your email address is not allowed due to special symbols or it's not in the whitelist.",
			})
			return
		}
	}
	if common.EmailAliasRestrictionEnabled {
		containsSpecialSymbols := strings.Contains(localPart, "+") || strings.Contains(localPart, ".")
		if containsSpecialSymbols {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "管理员已启用邮箱地址别名限制，您的邮箱地址由于包含特殊符号而被拒绝。",
			})
			return
		}
	}

	// 邮箱是否已被注册不能由这个匿名接口回答：对占用邮箱回「已被占用」等于
	// 把「该邮箱注册过本站」开成查询接口，攻击者据此筛出有效账号再做定向
	// 撞库。占用时同样回成功但不发信，与 SendPasswordResetEmail 同一策略：
	// 是否占用只能由本人通过「收到了验证码」得知。
	if model.IsEmailAlreadyTaken(email) {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
		})
		return
	}
	code := common.GenerateVerificationCode(6)
	common.RegisterVerificationCodeWithKey(email, code, common.EmailVerificationPurpose)
	subject := fmt.Sprintf("%s邮箱验证邮件", common.SystemName)
	content := fmt.Sprintf("<p>您好，你正在进行%s邮箱验证。</p>"+
		"<p>您的验证码为: <strong>%s</strong></p>"+
		"<p>验证码 %d 分钟内有效，如果不是本人操作，请忽略。</p>", common.SystemName, code, common.VerificationValidMinutes)
	if err := common.SendEmail(subject, email, content); err != nil {
		// 与 SendPasswordResetEmail 同一策略：发送失败只记日志、仍回成功。
		// 回错误会让「占用邮箱」与「未占用但邮服故障」在响应上可区分，重新
		// 打开枚举通道；能否收到邮件本身才是用户侧的信号。
		logger.LogError(c.Request.Context(), fmt.Sprintf("failed to send email verification to %s: %s", email, err.Error()))
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func buildPasswordResetLink(serverAddress, email, code string) string {
	return fmt.Sprintf("%s/user/reset?email=%s&token=%s", serverAddress, url.QueryEscape(email), url.QueryEscape(code))
}

func SendPasswordResetEmail(c *gin.Context) {
	email := c.Query("email")
	if err := common.Validate.Var(email, "required,email"); err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "无效的参数",
		})
		return
	}
	if model.IsEmailAlreadyTaken(email) {
		code := common.GenerateVerificationCode(0)
		common.RegisterVerificationCodeWithKey(email, code, common.PasswordResetPurpose)
		link := buildPasswordResetLink(system_setting.ServerAddress, email, code)
		subject := fmt.Sprintf("%s密码重置", common.SystemName)
		content := fmt.Sprintf("<p>您好，你正在进行%s密码重置。</p>"+
			"<p>点击 <a href='%s'>此处</a> 进行密码重置。</p>"+
			"<p>如果链接无法点击，请尝试点击下面的链接或将其复制到浏览器中打开：<br> %s </p>"+
			"<p>重置链接 %d 分钟内有效，如果不是本人操作，请忽略。</p>", common.SystemName, html.EscapeString(link), html.EscapeString(link), common.VerificationValidMinutes)
		err := common.SendEmail(subject, email, content)
		if err != nil {
			logger.LogError(c.Request.Context(), fmt.Sprintf("failed to send password reset email to %s: %s", email, err.Error()))
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
}

type PasswordResetRequest struct {
	Email string `json:"email"`
	Token string `json:"token"`
}

func ResetPassword(c *gin.Context) {
	var req PasswordResetRequest
	err := common.DecodeJson(c.Request.Body, &req)
	if err != nil || req.Email == "" || req.Token == "" {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "无效的参数",
		})
		return
	}
	if !common.VerifyCodeWithKey(req.Email, req.Token, common.PasswordResetPurpose) {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "重置链接非法或已过期",
		})
		return
	}
	password := common.GenerateVerificationCode(12)
	err = model.ResetUserPasswordByEmail(req.Email, password)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.DeleteKey(req.Email, common.PasswordResetPurpose)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    password,
	})
	return
}
