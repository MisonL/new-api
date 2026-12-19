package model

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/channel_routing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/log_retention_setting"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/performance_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"gorm.io/gorm"
)

type Option struct {
	Key   string `json:"key" gorm:"primaryKey"`
	Value string `json:"value"`
}

func AllOption() ([]*Option, error) {
	var options []*Option
	var err error
	err = DB.Find(&options).Error
	return options, err
}

func InitOptionMap() {
	common.OptionMapRWMutex.Lock()
	common.OptionMap = make(map[string]string)

	// 添加原有的系统配置
	common.OptionMap["FileUploadPermission"] = strconv.Itoa(common.FileUploadPermission)
	common.OptionMap["FileDownloadPermission"] = strconv.Itoa(common.FileDownloadPermission)
	common.OptionMap["ImageUploadPermission"] = strconv.Itoa(common.ImageUploadPermission)
	common.OptionMap["ImageDownloadPermission"] = strconv.Itoa(common.ImageDownloadPermission)
	common.OptionMap["PasswordLoginEnabled"] = strconv.FormatBool(common.PasswordLoginEnabled)
	common.OptionMap["PasswordRegisterEnabled"] = strconv.FormatBool(common.PasswordRegisterEnabled)
	common.OptionMap["EmailVerificationEnabled"] = strconv.FormatBool(common.EmailVerificationEnabled)
	common.OptionMap["GitHubOAuthEnabled"] = strconv.FormatBool(common.GitHubOAuthEnabled)
	common.OptionMap["LinuxDOOAuthEnabled"] = strconv.FormatBool(common.LinuxDOOAuthEnabled)
	common.OptionMap["TelegramOAuthEnabled"] = strconv.FormatBool(common.TelegramOAuthEnabled)
	common.OptionMap["WeChatAuthEnabled"] = strconv.FormatBool(common.WeChatAuthEnabled)
	common.OptionMap["TurnstileCheckEnabled"] = strconv.FormatBool(common.TurnstileCheckEnabled)
	common.OptionMap["RegisterEnabled"] = strconv.FormatBool(common.RegisterEnabled)
	common.OptionMap["AutomaticDisableChannelEnabled"] = strconv.FormatBool(common.AutomaticDisableChannelEnabled)
	common.OptionMap["AutomaticEnableChannelEnabled"] = strconv.FormatBool(common.AutomaticEnableChannelEnabled)
	common.OptionMap["GroupModelRouteHelperEnabled"] = strconv.FormatBool(common.GroupModelRouteHelperEnabled)
	common.OptionMap["LogConsumeEnabled"] = strconv.FormatBool(common.LogConsumeEnabled)
	common.OptionMap["DisplayInCurrencyEnabled"] = strconv.FormatBool(common.DisplayInCurrencyEnabled)
	common.OptionMap["DisplayTokenStatEnabled"] = strconv.FormatBool(common.DisplayTokenStatEnabled)
	common.OptionMap["DrawingEnabled"] = strconv.FormatBool(common.DrawingEnabled)
	common.OptionMap["TaskEnabled"] = strconv.FormatBool(common.TaskEnabled)
	common.OptionMap["DataExportEnabled"] = strconv.FormatBool(common.DataExportEnabled.Load())
	common.OptionMap["ChannelDisableThreshold"] = strconv.FormatFloat(common.ChannelDisableThreshold, 'f', -1, 64)
	common.OptionMap["EmailDomainRestrictionEnabled"] = strconv.FormatBool(common.EmailDomainRestrictionEnabled)
	common.OptionMap["EmailAliasRestrictionEnabled"] = strconv.FormatBool(common.EmailAliasRestrictionEnabled)
	common.OptionMap["EmailDomainWhitelist"] = strings.Join(common.EmailDomainWhitelistSnapshot(), ",")
	common.OptionMap["SMTPServer"] = ""
	common.OptionMap["SMTPFrom"] = ""
	common.OptionMap["SMTPPort"] = strconv.Itoa(common.SMTPPort)
	common.OptionMap["SMTPAccount"] = ""
	common.OptionMap["SMTPToken"] = ""
	common.OptionMap["SMTPSSLEnabled"] = strconv.FormatBool(common.SMTPSSLEnabled)
	common.OptionMap["SMTPForceAuthLogin"] = strconv.FormatBool(common.SMTPForceAuthLogin)
	common.OptionMap["Notice"] = ""
	common.OptionMap["About"] = ""
	common.OptionMap["HomePageContent"] = ""
	common.OptionMap["Footer"] = common.Footer
	common.OptionMap["SystemName"] = common.SystemName
	common.OptionMap["Logo"] = common.Logo
	common.OptionMap["ServerAddress"] = ""
	common.OptionMap["WorkerUrl"] = system_setting.WorkerUrl
	common.OptionMap["WorkerValidKey"] = system_setting.WorkerValidKey
	common.OptionMap["WorkerAllowHttpImageRequestEnabled"] = strconv.FormatBool(system_setting.WorkerAllowHttpImageRequestEnabled)
	common.OptionMap["PayAddress"] = ""
	common.OptionMap["CustomCallbackAddress"] = ""
	common.OptionMap["EpayId"] = ""
	common.OptionMap["EpayKey"] = ""
	common.OptionMap["Price"] = strconv.FormatFloat(operation_setting.Price, 'f', -1, 64)
	common.OptionMap["USDExchangeRate"] = strconv.FormatFloat(operation_setting.USDExchangeRate, 'f', -1, 64)
	common.OptionMap["MinTopUp"] = strconv.Itoa(operation_setting.MinTopUp)
	common.OptionMap["StripeMinTopUp"] = strconv.Itoa(setting.StripeMinTopUp)
	common.OptionMap["StripeApiSecret"] = setting.StripeApiSecret
	common.OptionMap["StripeWebhookSecret"] = setting.StripeWebhookSecret
	common.OptionMap["StripePriceId"] = setting.StripePriceId
	common.OptionMap["StripeUnitPrice"] = strconv.FormatFloat(setting.StripeUnitPrice, 'f', -1, 64)
	common.OptionMap["StripePromotionCodesEnabled"] = strconv.FormatBool(setting.StripePromotionCodesEnabled)
	common.OptionMap["CreemApiKey"] = setting.CreemApiKey
	common.OptionMap["CreemProducts"] = setting.CreemProducts
	common.OptionMap["CreemTestMode"] = strconv.FormatBool(setting.CreemTestMode)
	common.OptionMap["CreemWebhookSecret"] = setting.CreemWebhookSecret
	common.OptionMap["WaffoEnabled"] = strconv.FormatBool(setting.WaffoEnabled)
	common.OptionMap["WaffoApiKey"] = setting.WaffoApiKey
	common.OptionMap["WaffoPrivateKey"] = setting.WaffoPrivateKey
	common.OptionMap["WaffoPublicCert"] = setting.WaffoPublicCert
	common.OptionMap["WaffoSandboxPublicCert"] = setting.WaffoSandboxPublicCert
	common.OptionMap["WaffoSandboxApiKey"] = setting.WaffoSandboxApiKey
	common.OptionMap["WaffoSandboxPrivateKey"] = setting.WaffoSandboxPrivateKey
	common.OptionMap["WaffoSandbox"] = strconv.FormatBool(setting.WaffoSandbox)
	common.OptionMap["WaffoMerchantId"] = setting.WaffoMerchantId
	common.OptionMap["WaffoNotifyUrl"] = setting.WaffoNotifyUrl
	common.OptionMap["WaffoReturnUrl"] = setting.WaffoReturnUrl
	common.OptionMap["WaffoSubscriptionReturnUrl"] = setting.WaffoSubscriptionReturnUrl
	common.OptionMap["WaffoCurrency"] = setting.WaffoCurrency
	common.OptionMap["WaffoUnitPrice"] = strconv.FormatFloat(setting.WaffoUnitPrice, 'f', -1, 64)
	common.OptionMap["WaffoMinTopUp"] = strconv.Itoa(setting.WaffoMinTopUp)
	common.OptionMap["WaffoPayMethods"] = setting.WaffoPayMethods2JsonString()
	common.OptionMap["WaffoPancakeEnabled"] = strconv.FormatBool(setting.WaffoPancakeEnabled)
	common.OptionMap["WaffoPancakeSandbox"] = strconv.FormatBool(setting.WaffoPancakeSandbox)
	common.OptionMap["WaffoPancakeMerchantID"] = setting.WaffoPancakeMerchantID
	common.OptionMap["WaffoPancakePrivateKey"] = setting.WaffoPancakePrivateKey
	common.OptionMap["WaffoPancakeWebhookPublicKey"] = setting.WaffoPancakeWebhookPublicKey
	common.OptionMap["WaffoPancakeWebhookTestKey"] = setting.WaffoPancakeWebhookTestKey
	common.OptionMap["WaffoPancakeStoreID"] = setting.WaffoPancakeStoreID
	common.OptionMap["WaffoPancakeProductID"] = setting.WaffoPancakeProductID
	common.OptionMap["WaffoPancakeReturnURL"] = setting.WaffoPancakeReturnURL
	common.OptionMap["WaffoPancakeCurrency"] = setting.WaffoPancakeCurrency
	common.OptionMap["WaffoPancakeUnitPrice"] = strconv.FormatFloat(setting.WaffoPancakeUnitPrice, 'f', -1, 64)
	common.OptionMap["WaffoPancakeMinTopUp"] = strconv.Itoa(setting.WaffoPancakeMinTopUp)
	common.OptionMap["TopupGroupRatio"] = common.TopupGroupRatio2JSONString()
	common.OptionMap["Chats"] = setting.Chats2JsonString()
	common.OptionMap["AutoGroups"] = setting.AutoGroups2JsonString()
	common.OptionMap["DefaultUseAutoGroup"] = strconv.FormatBool(setting.DefaultUseAutoGroup)
	common.OptionMap["PayMethods"] = operation_setting.PayMethods2JsonString()
	common.OptionMap["GitHubClientId"] = ""
	common.OptionMap["GitHubClientSecret"] = ""
	common.OptionMap["TelegramBotToken"] = ""
	common.OptionMap["TelegramBotName"] = ""
	common.OptionMap["WeChatServerAddress"] = ""
	common.OptionMap["WeChatServerToken"] = ""
	common.OptionMap["WeChatAccountQRCodeImageURL"] = ""
	common.OptionMap["TurnstileSiteKey"] = ""
	common.OptionMap["TurnstileSecretKey"] = ""
	common.OptionMap["QuotaForNewUser"] = strconv.Itoa(common.QuotaForNewUser)
	common.OptionMap["QuotaForInviter"] = strconv.Itoa(common.QuotaForInviter)
	common.OptionMap["QuotaForInvitee"] = strconv.Itoa(common.QuotaForInvitee)
	common.OptionMap["InviteRebateRate"] = strconv.FormatFloat(common.InviteRebateRate, 'f', -1, 64)
	common.OptionMap["QuotaRemindThreshold"] = strconv.Itoa(common.QuotaRemindThreshold)
	common.OptionMap["PreConsumedQuota"] = strconv.Itoa(common.PreConsumedQuota)
	common.OptionMap["ModelRequestRateLimitCount"] = strconv.Itoa(setting.ModelRequestRateLimitCount)
	common.OptionMap["ModelRequestRateLimitDurationMinutes"] = strconv.Itoa(setting.ModelRequestRateLimitDurationMinutes)
	common.OptionMap["ModelRequestRateLimitSuccessCount"] = strconv.Itoa(setting.ModelRequestRateLimitSuccessCount)
	common.OptionMap["ModelRequestRateLimitGroup"] = setting.ModelRequestRateLimitGroup2JSONString()
	common.OptionMap["ModelRatio"] = ratio_setting.ModelRatio2JSONString()
	common.OptionMap["ModelPrice"] = ratio_setting.ModelPrice2JSONString()
	common.OptionMap["CacheRatio"] = ratio_setting.CacheRatio2JSONString()
	common.OptionMap["CreateCacheRatio"] = ratio_setting.CreateCacheRatio2JSONString()
	common.OptionMap["GroupRatio"] = ratio_setting.GroupRatio2JSONString()
	common.OptionMap["GroupGroupRatio"] = ratio_setting.GroupGroupRatio2JSONString()
	common.OptionMap["UserUsableGroups"] = setting.UserUsableGroups2JSONString()
	common.OptionMap["CompletionRatio"] = ratio_setting.CompletionRatio2JSONString()
	common.OptionMap["ImageRatio"] = ratio_setting.ImageRatio2JSONString()
	common.OptionMap["AudioRatio"] = ratio_setting.AudioRatio2JSONString()
	common.OptionMap["AudioCompletionRatio"] = ratio_setting.AudioCompletionRatio2JSONString()
	common.OptionMap["TopUpLink"] = common.TopUpLink
	//common.OptionMap["ChatLink"] = common.ChatLink
	//common.OptionMap["ChatLink2"] = common.ChatLink2
	common.OptionMap["QuotaPerUnit"] = strconv.FormatFloat(common.QuotaPerUnit, 'f', -1, 64)
	common.OptionMap["RetryTimes"] = strconv.Itoa(common.RetryTimes)
	common.OptionMap["UpstreamRateLimitRetryLimit"] = strconv.Itoa(operation_setting.GetUpstreamRateLimitRetryLimit())
	common.OptionMap["DataExportInterval"] = strconv.Itoa(common.DataExportInterval)
	common.OptionMap["DataExportDefaultTime"] = common.DataExportDefaultTime
	common.OptionMap["DefaultCollapseSidebar"] = strconv.FormatBool(common.DefaultCollapseSidebar)
	common.OptionMap["RequestHeaderPolicyDefaultMode"] = "prefer_channel"
	common.OptionMap["RequestHeaderPolicyAuxiliaryRequestsEnabled"] = "true"
	common.OptionMap["MjNotifyEnabled"] = strconv.FormatBool(setting.MjNotifyEnabled)
	common.OptionMap["MjAccountFilterEnabled"] = strconv.FormatBool(setting.MjAccountFilterEnabled)
	common.OptionMap["MjModeClearEnabled"] = strconv.FormatBool(setting.MjModeClearEnabled)
	common.OptionMap["MjForwardUrlEnabled"] = strconv.FormatBool(setting.MjForwardUrlEnabled)
	common.OptionMap["MjActionCheckSuccessEnabled"] = strconv.FormatBool(setting.MjActionCheckSuccessEnabled)
	common.OptionMap["CheckSensitiveEnabled"] = strconv.FormatBool(setting.CheckSensitiveEnabled)
	common.OptionMap["DemoSiteEnabled"] = strconv.FormatBool(operation_setting.DemoSiteEnabled)
	common.OptionMap["SelfUseModeEnabled"] = strconv.FormatBool(operation_setting.SelfUseModeEnabled)
	common.OptionMap["ModelRequestRateLimitEnabled"] = strconv.FormatBool(setting.ModelRequestRateLimitEnabled)
	// Seed the admin exemption from the environment on first run. A stored
	// option value overrides this through loadOptionsFromDatabase() below.
	operation_setting.SetRateLimitAdminExempt(common.RateLimitAdminExemptDefault)
	common.OptionMap["GlobalRateLimitAdminExemptEnabled"] = strconv.FormatBool(operation_setting.GetRateLimitAdminExempt())
	common.OptionMap["CheckSensitiveOnPromptEnabled"] = strconv.FormatBool(setting.CheckSensitiveOnPromptEnabled)
	common.OptionMap["StopOnSensitiveEnabled"] = strconv.FormatBool(setting.StopOnSensitiveEnabled)
	common.OptionMap["SensitiveWords"] = setting.SensitiveWordsToString()
	common.OptionMap["StreamCacheQueueLength"] = strconv.Itoa(setting.StreamCacheQueueLength)
	common.OptionMap["AutomaticDisableKeywords"] = operation_setting.AutomaticDisableKeywordsToString()
	common.OptionMap["AutomaticDisableStatusCodes"] = operation_setting.AutomaticDisableStatusCodesToString()
	common.OptionMap["AutomaticRetryStatusCodes"] = operation_setting.AutomaticRetryStatusCodesToString()
	common.OptionMap["ExposeRatioEnabled"] = strconv.FormatBool(ratio_setting.IsExposeRatioEnabled())

	// 自动添加所有注册的模型配置
	modelConfigs := config.GlobalConfig.ExportAllConfigs()
	for k, v := range modelConfigs {
		common.OptionMap[k] = v
	}

	common.OptionMapRWMutex.Unlock()
	loadOptionsFromDatabase()
	diagnoseSearchSettingConfig()
}

func loadOptionsFromDatabase() {
	options, _ := AllOption()
	for _, option := range options {
		err := updateOptionMap(option.Key, option.Value)
		if err != nil {
			common.SysLog("failed to update option map: " + err.Error())
		}
	}
}

func SyncOptions(frequency int) {
	common.SleepBeforeMaintenanceLoop(common.OptionsSyncInitialDelay)
	for {
		time.Sleep(time.Duration(frequency) * time.Second)
		common.SysLog("syncing options from database")
		common.RunMaintenanceTickSafely("options sync", loadOptionsFromDatabase)
	}
}

// optionWriteMutex serializes option writers: the database row and the
// in-memory snapshots (OptionMap and the ConfigManager modules) must move
// together. Without it, two writers of the same key can interleave (A commits,
// B commits, B publishes, A publishes) and leave the process serving a value
// the database no longer holds until the next periodic reload.
var optionWriteMutex sync.Mutex

func UpdateOption(key string, value string) error {
	normalizedValue, err := normalizeOptionValueForInMemoryConfig(key, value)
	if err != nil {
		return err
	}
	if err := validateOptionValue(key, normalizedValue); err != nil {
		return err
	}

	optionWriteMutex.Lock()
	defer optionWriteMutex.Unlock()

	if err := validateConfigCandidates(map[string]string{key: normalizedValue}); err != nil {
		return err
	}

	// Save to database first
	option := Option{
		Key: key,
	}
	// https://gorm.io/docs/update.html#Save-All-Fields
	if err := DB.FirstOrCreate(&option, Option{Key: key}).Error; err != nil {
		return err
	}
	option.Value = normalizedValue
	// Save is a combination function.
	// If save value does not contain primary key, it will execute Create,
	// otherwise it will execute Update (with all fields).
	if err := DB.Save(&option).Error; err != nil {
		return err
	}
	// Update OptionMap
	return updateOptionMap(key, normalizedValue)
}

// UpdateOptions persists several related options in one transaction and only
// publishes them to the in-memory configuration after the commit. Writing them
// one by one (UpdateOption) leaves mutually dependent values half-applied when
// a later write fails, or briefly mixed for concurrent readers.
func UpdateOptions(updates map[string]string) error {
	if len(updates) == 0 {
		return nil
	}
	keys := make([]string, 0, len(updates))
	normalized := make(map[string]string, len(updates))
	for key, value := range updates {
		normalizedValue, err := normalizeOptionValueForInMemoryConfig(key, value)
		if err != nil {
			return err
		}
		if err := validateOptionValue(key, normalizedValue); err != nil {
			return err
		}
		keys = append(keys, key)
		normalized[key] = normalizedValue
	}
	sort.Strings(keys)
	optionWriteMutex.Lock()
	defer optionWriteMutex.Unlock()
	if err := validateConfigCandidates(normalized); err != nil {
		return err
	}
	if err := DB.Transaction(func(tx *gorm.DB) error {
		for _, key := range keys {
			option := Option{Key: key}
			if err := tx.FirstOrCreate(&option, Option{Key: key}).Error; err != nil {
				return err
			}
			option.Value = normalized[key]
			if err := tx.Save(&option).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	// Publish module-scoped keys as one snapshot per module: the underlying
	// ConfigManager.Update applies the whole map under one write lock, so a
	// concurrent module reader (ReadLive, the routing hot path) observes either
	// the previous configuration or the complete batch, never a mix.
	moduleSnapshots := make(map[string]map[string]string)
	for _, key := range keys {
		configName, configKey, ok := splitRegisteredConfigKey(key)
		if !ok {
			continue
		}
		if moduleSnapshots[configName] == nil {
			moduleSnapshots[configName] = make(map[string]string)
		}
		moduleSnapshots[configName][configKey] = normalized[key]
	}
	moduleNames := make([]string, 0, len(moduleSnapshots))
	for name := range moduleSnapshots {
		moduleNames = append(moduleNames, name)
	}
	sort.Strings(moduleNames)
	if len(moduleNames) > 0 {
		common.OptionMapRWMutex.Lock()
		for _, key := range keys {
			if _, _, ok := splitRegisteredConfigKey(key); ok {
				common.OptionMap[key] = normalized[key]
			}
		}
		common.OptionMapRWMutex.Unlock()
	}
	for _, name := range moduleNames {
		if err := config.GlobalConfig.Update(name, moduleSnapshots[name]); err != nil {
			// The batch is already durable; mirror handleConfigUpdate: log and
			// keep publishing the remaining keys rather than reporting a false
			// total failure.
			common.SysError("failed to update config module " + name + ": " + err.Error())
			continue
		}
		postProcessConfigModuleUpdate(name)
	}
	for _, key := range keys {
		if _, _, ok := splitRegisteredConfigKey(key); ok {
			continue // published with its module snapshot above
		}
		if err := updateOptionMap(key, normalized[key]); err != nil {
			return err
		}
	}
	return nil
}

// pricingAffectingOptions 列出 updateOptionMap 会改动定价快照内容的配置项。
//
// pricingMap 是进程内快照、TTL 一分钟；这些键更新后若不主动失效，/api/pricing
// 会继续展示旧倍率，而计费侧已按新值执行。
var pricingAffectingOptions = map[string]struct{}{
	"ModelRatio":           {},
	"CompletionRatio":      {},
	"ModelPrice":           {},
	"CacheRatio":           {},
	"CreateCacheRatio":     {},
	"ImageRatio":           {},
	"AudioRatio":           {},
	"AudioCompletionRatio": {},
}

func updateOptionMap(key string, value string) (err error) {
	value, err = normalizeOptionValueForInMemoryConfig(key, value)
	if err != nil {
		return err
	}

	common.OptionMapRWMutex.Lock()
	defer common.OptionMapRWMutex.Unlock()
	previousValue, existed := common.OptionMap[key]
	common.OptionMap[key] = value

	// 检查是否是模型配置 - 使用更规范的方式处理
	if handleConfigUpdate(key, value) {
		return nil // 已由配置系统处理
	}

	// 处理传统配置项...
	if strings.HasSuffix(key, "Permission") {
		intValue, _ := strconv.Atoi(value)
		switch key {
		case "FileUploadPermission":
			common.FileUploadPermission = intValue
		case "FileDownloadPermission":
			common.FileDownloadPermission = intValue
		case "ImageUploadPermission":
			common.ImageUploadPermission = intValue
		case "ImageDownloadPermission":
			common.ImageDownloadPermission = intValue
		}
	}
	if strings.HasSuffix(key, "Enabled") || key == "DefaultCollapseSidebar" || key == "DefaultUseAutoGroup" || key == "SMTPForceAuthLogin" {
		boolValue := value == "true"
		switch key {
		case "PasswordRegisterEnabled":
			common.PasswordRegisterEnabled = boolValue
		case "PasswordLoginEnabled":
			common.PasswordLoginEnabled = boolValue
		case "EmailVerificationEnabled":
			common.EmailVerificationEnabled = boolValue
		case "GitHubOAuthEnabled":
			common.GitHubOAuthEnabled = boolValue
		case "LinuxDOOAuthEnabled":
			common.LinuxDOOAuthEnabled = boolValue
		case "WeChatAuthEnabled":
			common.WeChatAuthEnabled = boolValue
		case "TelegramOAuthEnabled":
			common.TelegramOAuthEnabled = boolValue
		case "TurnstileCheckEnabled":
			common.TurnstileCheckEnabled = boolValue
		case "RegisterEnabled":
			common.RegisterEnabled = boolValue
		case "EmailDomainRestrictionEnabled":
			common.EmailDomainRestrictionEnabled = boolValue
		case "EmailAliasRestrictionEnabled":
			common.EmailAliasRestrictionEnabled = boolValue
		case "AutomaticDisableChannelEnabled":
			common.AutomaticDisableChannelEnabled = boolValue
		case "AutomaticEnableChannelEnabled":
			common.AutomaticEnableChannelEnabled = boolValue
		case "GroupModelRouteHelperEnabled":
			common.GroupModelRouteHelperEnabled = boolValue
		case "LogConsumeEnabled":
			common.LogConsumeEnabled = boolValue
		case "DisplayInCurrencyEnabled":
			// 兼容旧字段：同步到新配置 general_setting.quota_display_type（运行时生效）
			// true -> USD, false -> TOKENS
			newVal := "USD"
			if !boolValue {
				newVal = "TOKENS"
			}
			if err := config.GlobalConfig.Update("general_setting", map[string]string{"quota_display_type": newVal}); err != nil {
				common.SysError("failed to sync DisplayInCurrencyEnabled to general_setting: " + err.Error())
			}
		case "DisplayTokenStatEnabled":
			common.DisplayTokenStatEnabled = boolValue
		case "DrawingEnabled":
			common.DrawingEnabled = boolValue
		case "TaskEnabled":
			common.TaskEnabled = boolValue
		case "DataExportEnabled":
			common.DataExportEnabled.Store(boolValue)
		case "DefaultCollapseSidebar":
			common.DefaultCollapseSidebar = boolValue
		case "MjNotifyEnabled":
			setting.MjNotifyEnabled = boolValue
		case "MjAccountFilterEnabled":
			setting.MjAccountFilterEnabled = boolValue
		case "MjModeClearEnabled":
			setting.MjModeClearEnabled = boolValue
		case "MjForwardUrlEnabled":
			setting.MjForwardUrlEnabled = boolValue
		case "MjActionCheckSuccessEnabled":
			setting.MjActionCheckSuccessEnabled = boolValue
		case "CheckSensitiveEnabled":
			setting.CheckSensitiveEnabled = boolValue
		case "DemoSiteEnabled":
			operation_setting.DemoSiteEnabled = boolValue
		case "SelfUseModeEnabled":
			operation_setting.SelfUseModeEnabled = boolValue
		case "CheckSensitiveOnPromptEnabled":
			setting.CheckSensitiveOnPromptEnabled = boolValue
		case "ModelRequestRateLimitEnabled":
			setting.SetModelRequestRateLimitEnabled(boolValue)
		case "GlobalRateLimitAdminExemptEnabled":
			operation_setting.SetRateLimitAdminExempt(boolValue)
		case "StopOnSensitiveEnabled":
			setting.StopOnSensitiveEnabled = boolValue
		case "SMTPSSLEnabled":
			common.SMTPSSLEnabled = boolValue
		case "SMTPForceAuthLogin":
			common.SMTPForceAuthLogin = boolValue
		case "WorkerAllowHttpImageRequestEnabled":
			system_setting.WorkerAllowHttpImageRequestEnabled = boolValue
		case "DefaultUseAutoGroup":
			setting.DefaultUseAutoGroup = boolValue
		case "ExposeRatioEnabled":
			ratio_setting.SetExposeRatioEnabled(boolValue)
		}
	}
	switch key {
	case "EmailDomainWhitelist":
		common.SetEmailDomainWhitelist(strings.Split(value, ","))
	case "SMTPServer":
		common.SMTPServer = value
	case "SMTPPort":
		intValue, _ := strconv.Atoi(value)
		common.SMTPPort = intValue
	case "SMTPAccount":
		common.SMTPAccount = value
	case "SMTPFrom":
		common.SMTPFrom = value
	case "SMTPToken":
		common.SMTPToken = value
	case "ServerAddress":
		system_setting.ServerAddress = value
	case "WorkerUrl":
		system_setting.WorkerUrl = value
	case "WorkerValidKey":
		system_setting.WorkerValidKey = value
	case "PayAddress":
		operation_setting.PayAddress = value
	case "Chats":
		err = setting.UpdateChatsByJsonString(value)
	case "AutoGroups":
		err = setting.UpdateAutoGroupsByJsonString(value)
	case "CustomCallbackAddress":
		operation_setting.CustomCallbackAddress = value
	case "EpayId":
		operation_setting.EpayId = value
	case "EpayKey":
		operation_setting.EpayKey = value
	case "Price":
		operation_setting.Price, _ = strconv.ParseFloat(value, 64)
	case "USDExchangeRate":
		operation_setting.USDExchangeRate, _ = strconv.ParseFloat(value, 64)
	case "MinTopUp":
		operation_setting.MinTopUp, _ = strconv.Atoi(value)
	case "StripeApiSecret":
		setting.StripeApiSecret = value
	case "StripeWebhookSecret":
		setting.StripeWebhookSecret = value
	case "StripePriceId":
		setting.StripePriceId = value
	case "StripeUnitPrice":
		setting.StripeUnitPrice, _ = strconv.ParseFloat(value, 64)
	case "StripeMinTopUp":
		setting.StripeMinTopUp, _ = strconv.Atoi(value)
	case "StripePromotionCodesEnabled":
		setting.StripePromotionCodesEnabled = value == "true"
	case "CreemApiKey":
		setting.CreemApiKey = value
	case "CreemProducts":
		setting.CreemProducts = value
	case "CreemTestMode":
		setting.CreemTestMode = value == "true"
	case "CreemWebhookSecret":
		setting.CreemWebhookSecret = value
	case "WaffoEnabled":
		setting.WaffoEnabled = value == "true"
	case "WaffoApiKey":
		setting.WaffoApiKey = value
	case "WaffoPrivateKey":
		setting.WaffoPrivateKey = value
	case "WaffoPublicCert":
		setting.WaffoPublicCert = value
	case "WaffoSandboxPublicCert":
		setting.WaffoSandboxPublicCert = value
	case "WaffoSandboxApiKey":
		setting.WaffoSandboxApiKey = value
	case "WaffoSandboxPrivateKey":
		setting.WaffoSandboxPrivateKey = value
	case "WaffoSandbox":
		setting.WaffoSandbox = value == "true"
	case "WaffoMerchantId":
		setting.WaffoMerchantId = value
	case "WaffoNotifyUrl":
		setting.WaffoNotifyUrl = value
	case "WaffoReturnUrl":
		setting.WaffoReturnUrl = value
	case "WaffoSubscriptionReturnUrl":
		setting.WaffoSubscriptionReturnUrl = value
	case "WaffoCurrency":
		setting.WaffoCurrency = value
	case "WaffoUnitPrice":
		setting.WaffoUnitPrice, _ = strconv.ParseFloat(value, 64)
	case "WaffoMinTopUp":
		setting.WaffoMinTopUp, _ = strconv.Atoi(value)
	case "WaffoPancakeEnabled":
		setting.WaffoPancakeEnabled = value == "true"
	case "WaffoPancakeSandbox":
		setting.WaffoPancakeSandbox = value == "true"
	case "WaffoPancakeMerchantID":
		setting.WaffoPancakeMerchantID = value
	case "WaffoPancakePrivateKey":
		setting.WaffoPancakePrivateKey = value
	case "WaffoPancakeWebhookPublicKey":
		setting.WaffoPancakeWebhookPublicKey = value
	case "WaffoPancakeWebhookTestKey":
		setting.WaffoPancakeWebhookTestKey = value
	case "WaffoPancakeStoreID":
		setting.WaffoPancakeStoreID = value
	case "WaffoPancakeProductID":
		setting.WaffoPancakeProductID = value
	case "WaffoPancakeReturnURL":
		setting.WaffoPancakeReturnURL = value
	case "WaffoPancakeCurrency":
		setting.WaffoPancakeCurrency = value
	case "WaffoPancakeUnitPrice":
		setting.WaffoPancakeUnitPrice, _ = strconv.ParseFloat(value, 64)
	case "WaffoPancakeMinTopUp":
		setting.WaffoPancakeMinTopUp, _ = strconv.Atoi(value)
	case "TopupGroupRatio":
		err = common.UpdateTopupGroupRatioByJSONString(value)
	case "GitHubClientId":
		common.GitHubClientId = value
	case "GitHubClientSecret":
		common.GitHubClientSecret = value
	case "LinuxDOClientId":
		common.LinuxDOClientId = value
	case "LinuxDOClientSecret":
		common.LinuxDOClientSecret = value
	case "LinuxDOMinimumTrustLevel":
		common.LinuxDOMinimumTrustLevel, _ = strconv.Atoi(value)
	case "Footer":
		common.Footer = value
	case "SystemName":
		common.SystemName = value
	case "Logo":
		common.Logo = value
	case "WeChatServerAddress":
		common.WeChatServerAddress = value
	case "WeChatServerToken":
		common.WeChatServerToken = value
	case "WeChatAccountQRCodeImageURL":
		common.WeChatAccountQRCodeImageURL = value
	case "TelegramBotToken":
		common.TelegramBotToken = value
	case "TelegramBotName":
		common.TelegramBotName = value
	case "TurnstileSiteKey":
		common.TurnstileSiteKey = value
	case "TurnstileSecretKey":
		common.TurnstileSecretKey = value
	case "QuotaForNewUser":
		common.QuotaForNewUser, _ = strconv.Atoi(value)
	case "QuotaForInviter":
		common.QuotaForInviter, _ = strconv.Atoi(value)
	case "QuotaForInvitee":
		common.QuotaForInvitee, _ = strconv.Atoi(value)
	case "InviteRebateRate":
		common.InviteRebateRate, _ = strconv.ParseFloat(value, 64)
	case "QuotaRemindThreshold":
		common.QuotaRemindThreshold, _ = strconv.Atoi(value)
	case "PreConsumedQuota":
		common.PreConsumedQuota, _ = strconv.Atoi(value)
	case "ModelRequestRateLimitCount":
		intValue, _ := strconv.Atoi(value)
		setting.SetModelRequestRateLimitScalars(nil, &intValue, nil)
	case "ModelRequestRateLimitDurationMinutes":
		intValue, _ := strconv.Atoi(value)
		setting.SetModelRequestRateLimitScalars(&intValue, nil, nil)
	case "ModelRequestRateLimitSuccessCount":
		intValue, _ := strconv.Atoi(value)
		setting.SetModelRequestRateLimitScalars(nil, nil, &intValue)
	case "ModelRequestRateLimitGroup":
		err = setting.UpdateModelRequestRateLimitGroupByJSONString(value)
	case "RetryTimes":
		common.RetryTimes, _ = strconv.Atoi(value)
	case "UpstreamRateLimitRetryLimit":
		limit, _ := strconv.Atoi(value)
		operation_setting.SetUpstreamRateLimitRetryLimit(limit)
	case "DataExportInterval":
		// 刷盘间隔必须为正整数分钟：0/负数让 UpdateQuotaData 的 Sleep 立即
		// 返回，变成持续持锁打数据库的紧循环；非数字被 Atoi 吞成 0 同理。
		interval, parseErr := strconv.Atoi(strings.TrimSpace(value))
		if parseErr != nil || interval <= 0 {
			common.SysLog("invalid DataExportInterval ignored: " + value)
			break
		}
		common.DataExportInterval = interval
	case "DataExportDefaultTime":
		common.DataExportDefaultTime = value
	case "ModelRatio":
		err = ratio_setting.UpdateModelRatioByJSONString(value)
	case "GroupRatio":
		err = ratio_setting.UpdateGroupRatioByJSONString(value)
	case "GroupGroupRatio":
		err = ratio_setting.UpdateGroupGroupRatioByJSONString(value)
	case "UserUsableGroups":
		err = setting.UpdateUserUsableGroupsByJSONString(value)
	case "CompletionRatio":
		err = ratio_setting.UpdateCompletionRatioByJSONString(value)
	case "ModelPrice":
		err = ratio_setting.UpdateModelPriceByJSONString(value)
	case "CacheRatio":
		err = ratio_setting.UpdateCacheRatioByJSONString(value)
	case "CreateCacheRatio":
		err = ratio_setting.UpdateCreateCacheRatioByJSONString(value)
	case "ImageRatio":
		err = ratio_setting.UpdateImageRatioByJSONString(value)
	case "AudioRatio":
		err = ratio_setting.UpdateAudioRatioByJSONString(value)
	case "AudioCompletionRatio":
		err = ratio_setting.UpdateAudioCompletionRatioByJSONString(value)
	case "TopUpLink":
		common.TopUpLink = value
	//case "ChatLink":
	//	common.ChatLink = value
	//case "ChatLink2":
	//	common.ChatLink2 = value
	case "ChannelDisableThreshold":
		common.ChannelDisableThreshold, _ = strconv.ParseFloat(value, 64)
	case "QuotaPerUnit":
		common.QuotaPerUnit, _ = strconv.ParseFloat(value, 64)
	case "SensitiveWords":
		setting.SensitiveWordsFromString(value)
	case "AutomaticDisableKeywords":
		operation_setting.AutomaticDisableKeywordsFromString(value)
	case "AutomaticDisableStatusCodes":
		err = operation_setting.AutomaticDisableStatusCodesFromString(value)
	case "AutomaticRetryStatusCodes":
		err = operation_setting.AutomaticRetryStatusCodesFromString(value)
	case "StreamCacheQueueLength":
		setting.StreamCacheQueueLength, _ = strconv.Atoi(value)
	case "PayMethods":
		err = operation_setting.UpdatePayMethodsByJsonString(value)
	case "WaffoPayMethods":
		// WaffoPayMethods is read directly from OptionMap via setting.GetWaffoPayMethods().
		// The value is already stored in OptionMap at the top of this function (line: common.OptionMap[key] = value).
		// No additional in-memory variable to update.
	}
	if err == nil && (!existed || previousValue != value) {
		if _, affectsPricing := pricingAffectingOptions[key]; affectsPricing {
			InvalidatePricingCache()
		}
	}
	return err
}

func normalizeOptionValueForInMemoryConfig(key string, value string) (string, error) {
	if strings.HasPrefix(key, operation_setting.ConfigName+".") {
		return operation_setting.NormalizeValue(strings.TrimPrefix(key, operation_setting.ConfigName+"."), value)
	}
	if strings.HasPrefix(key, log_retention_setting.ConfigName+".") {
		return log_retention_setting.NormalizeValue(strings.TrimPrefix(key, log_retention_setting.ConfigName+"."), value)
	}
	if strings.HasPrefix(key, channel_routing_setting.ConfigName+".") {
		return channel_routing_setting.NormalizeValue(strings.TrimPrefix(key, channel_routing_setting.ConfigName+"."), value)
	}
	switch key {
	case "global.chat_completions_to_responses_policy":
		return model_setting.NormalizeChatCompletionsToResponsesPolicyJSON(value)
	case "RequestHeaderPolicyAuxiliaryRequestsEnabled":
		enabled, err := strconv.ParseBool(strings.TrimSpace(value))
		if err != nil {
			return "", errors.New("RequestHeaderPolicyAuxiliaryRequestsEnabled 值不合法")
		}
		return strconv.FormatBool(enabled), nil
	case "InviteRebateRate":
		return normalizeInviteRebateRate(value)
	case "UpstreamRateLimitRetryLimit":
		return operation_setting.NormalizeUpstreamRateLimitRetryLimit(value)
	case "general_setting.channel_health_enabled":
		return operation_setting.NormalizeChannelHealthEnabled(value)
	case "general_setting.channel_health_cooldown_seconds":
		return operation_setting.NormalizeChannelHealthCooldownSeconds(value)
	case "general_setting.channel_health_probe_lease_seconds":
		return operation_setting.NormalizeChannelHealthProbeLeaseSeconds(value)
	case "GlobalRateLimitAdminExemptEnabled":
		return operation_setting.NormalizeRateLimitAdminExempt(value)
	default:
		if isBooleanOptionKey(key) {
			enabled, err := strconv.ParseBool(strings.TrimSpace(value))
			if err != nil {
				return "", errors.New(key + " 值不合法")
			}
			return strconv.FormatBool(enabled), nil
		}
		// Every other branch returns a canonical form, and the consumers of a
		// plain value parse it with strconv without trimming: the layered config
		// system uses ParseBool/ParseInt and skips the field on failure, and
		// updateOptionMap uses Atoi/ParseFloat and discards the error. A value
		// that arrives with surrounding whitespace therefore passes validation,
		// is stored as-is, and then silently fails to apply. Trim here so the
		// stored value is the one the consumer can actually parse.
		return strings.TrimSpace(value), nil
	}
}

// isBooleanOptionKey reports whether updateOptionMap treats this key as a
// switch, so that normalization and consumption agree on the same set. The
// predicate mirrors the branch there: any "Enabled" suffix, plus the few
// explicitly named switches that do not carry it.
func isBooleanOptionKey(key string) bool {
	// model_deployment.ionet.enabled is the one dotted key that is consumed
	// with a literal-true comparison instead of through the layered config
	// system: controller/deployment.go reads it straight out of OptionMap.
	// It therefore needs the same canonicalization as the top-level switches.
	if key == "model_deployment.ionet.enabled" {
		return true
	}
	// Every other dotted key belongs to the layered config system, which
	// reflects it into its own struct and does not use the literal-true
	// comparison.
	if strings.Contains(key, ".") {
		return false
	}
	if strings.HasSuffix(key, "Enabled") {
		return true
	}
	switch key {
	case "DefaultCollapseSidebar", "DefaultUseAutoGroup", "SMTPForceAuthLogin",
		"CreemTestMode", "WaffoSandbox", "WaffoPancakeSandbox":
		return true
	}
	return false
}

func normalizeInviteRebateRate(value string) (string, error) {
	rate, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || math.IsNaN(rate) || math.IsInf(rate, 0) {
		return "", errors.New("邀请充值返利比例必须是 0 到 100 之间的数字")
	}
	if rate < common.InviteRebateRateMin || rate > common.InviteRebateRateMax {
		return "", errors.New("邀请充值返利比例必须在 0 到 100 之间")
	}
	return strconv.FormatFloat(rate, 'f', -1, 64), nil
}

func validateOptionValue(key string, value string) error {
	if strings.HasPrefix(key, operation_setting.ConfigName+".") {
		return operation_setting.ValidateValue(strings.TrimPrefix(key, operation_setting.ConfigName+"."), value)
	}
	if strings.HasPrefix(key, log_retention_setting.ConfigName+".") {
		return log_retention_setting.ValidateValue(strings.TrimPrefix(key, log_retention_setting.ConfigName+"."), value)
	}
	if strings.HasPrefix(key, channel_routing_setting.ConfigName+".") {
		return channel_routing_setting.ValidateValue(strings.TrimPrefix(key, channel_routing_setting.ConfigName+"."), value)
	}
	switch key {
	// 这两个值是金额换算与通道延迟判定的除数/阈值，非有限值或非正值会让
	// 全部计价与自动禁用判定失真（NaN 阈值使每次测试都判超时）。
	case "QuotaPerUnit":
		return validatePositiveFiniteFloat(key, value, false)
	case "ChannelDisableThreshold":
		return validatePositiveFiniteFloat(key, value, true)
	case "billing_setting.billing_mode":
		return billing_setting.ValidateBillingModeJSON(value)
	case "billing_setting.billing_expr":
		return billing_setting.ValidateBillingExprJSON(value)
	case "tool_price_setting.prices":
		return operation_setting.ValidateToolPriceJSON(value)
	case "RequestHeaderPolicyDefaultMode":
		switch strings.TrimSpace(value) {
		case "prefer_channel", "prefer_tag", "merge":
			return nil
		default:
			return errors.New("RequestHeaderPolicyDefaultMode 值不合法")
		}
	case "RequestHeaderPolicyAuxiliaryRequestsEnabled":
		_, err := strconv.ParseBool(strings.TrimSpace(value))
		if err != nil {
			return errors.New("RequestHeaderPolicyAuxiliaryRequestsEnabled 值不合法")
		}
		return nil
	case "InviteRebateRate":
		_, err := normalizeInviteRebateRate(value)
		return err
	case "checkin_setting.min_quota", "checkin_setting.max_quota":
		// 签到奖励直接加到用户 quota 上：负值是扣钱，min > max 会让实际发放
		// 退化成固定 min。ConfigManager 对整数字段本身不做非负校验，前端
		// 表单的 min(0) 也只保护 UI。
		_, err := operation_setting.NormalizeCheckinQuota(strings.TrimPrefix(key, "checkin_setting."), value)
		return err
	case "general_setting.channel_health_enabled":
		_, err := operation_setting.NormalizeChannelHealthEnabled(value)
		return err
	case "general_setting.channel_health_cooldown_seconds":
		_, err := operation_setting.NormalizeChannelHealthCooldownSeconds(value)
		return err
	case "general_setting.channel_health_probe_lease_seconds":
		_, err := operation_setting.NormalizeChannelHealthProbeLeaseSeconds(value)
		return err
	case "GlobalRateLimitAdminExemptEnabled":
		_, err := operation_setting.NormalizeRateLimitAdminExempt(value)
		return err
	case "DataExportInterval":
		// 在写库之前拒绝坏值：只靠 updateOptionMap 的兜底会让坏值持久化，
		// 重启后仍被读回。
		interval, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || interval <= 0 {
			return errors.New("DataExportInterval 必须为正整数分钟")
		}
		return nil
	case "ModelRatio", "ModelPrice", "CompletionRatio", "CacheRatio", "CreateCacheRatio",
		"ImageRatio", "AudioRatio", "AudioCompletionRatio", "GroupRatio":
		// These run before the DB write so a rejected payload never lands in the
		// options table. Validation in the ratio_setting setters alone is too
		// late: UpdateOption persists first and dispatches second, leaving the
		// bad value stored and only the in-memory table untouched.
		return ratio_setting.ValidateNonNegativeRatioJSON(value)
	case "GroupGroupRatio":
		return ratio_setting.ValidateNonNegativeNestedRatioJSON(value)
	case "group_ratio_setting.group_ratio":
		// The dotted key bypasses UpdateGroupRatioByJSONString: the generic
		// dispatch hands it to the layered config system, which unmarshals
		// straight into the RWMap field. Without this case the same negative
		// ratio that the top-level key rejects lands in the live table.
		return ratio_setting.ValidateNonNegativeRatioJSON(value)
	case "group_ratio_setting.group_group_ratio":
		return ratio_setting.ValidateNonNegativeNestedRatioJSON(value)
	default:
		return nil
	}
}

// splitRegisteredConfigKey reports whether key names a field of a registered
// layered config module ("<module>.<field>") and returns its parts.
func splitRegisteredConfigKey(key string) (configName, configKey string, ok bool) {
	parts := strings.SplitN(key, ".", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	if config.GlobalConfig.Get(parts[0]) == nil {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// postProcessConfigModuleUpdate runs the per-module side effects that must
// follow a config module update.
func postProcessConfigModuleUpdate(configName string) {
	switch configName {
	case "performance_setting":
		performance_setting.UpdateAndSync()
	case "tool_price_setting":
		operation_setting.RebuildToolPriceIndex()
	case "billing_setting":
		InvalidatePricingCache()
		ratio_setting.InvalidateExposedDataCache()
	case "theme":
		system_setting.UpdateAndSyncTheme()
	}
}

// handleConfigUpdate 处理分层配置更新，返回是否已处理
func handleConfigUpdate(key, value string) bool {
	parts := strings.SplitN(key, ".", 2)
	if len(parts) != 2 {
		return false // 不是分层配置
	}

	configName := parts[0]
	configKey := parts[1]

	// 获取配置对象
	cfg := config.GlobalConfig.Get(configName)
	if cfg == nil {
		return false // 未注册的配置
	}

	// 更新配置（写入必须经 ConfigManager.Update 持锁，否则与热路径读取竞争）
	configMap := map[string]string{
		configKey: value,
	}
	if err := config.GlobalConfig.Update(configName, configMap); err != nil {
		common.SysError("failed to update config " + configName + "." + configKey + ": " + err.Error())
		return true
	}

	postProcessConfigModuleUpdate(configName)

	return true // 已处理
}

// validatePositiveFiniteFloat 校验数值型系统选项：必须是有限数，且大于 0；
// allowZero 时允许 0（ChannelDisableThreshold=0 表示按默认逻辑处理）。
func validatePositiveFiniteFloat(key, value string, allowZero bool) error {
	parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
		return fmt.Errorf("%s 必须是有限数值", key)
	}
	if parsed < 0 || (!allowZero && parsed == 0) {
		return fmt.Errorf("%s 必须大于 0", key)
	}
	return nil
}

// validateConfigCandidates 在 optionWriteMutex 内、写库之前校验候选合并快照。
// 单键 validateOptionValue 看不到同一批 UpdateOptions 里尚未发布的另一个候选值：
// 例如同时改 search_setting.billing_tool_name 与 tool_price_setting.prices，
// 或删除仍被引用的价格键，只有把候选叠加到当前快照上才能判断。
func validateConfigCandidates(normalized map[string]string) error {
	searchTouched := false
	pricesTouched := false
	var pricesCandidate map[string]float64
	searchFields := make(map[string]string)
	for key, value := range normalized {
		switch {
		case strings.HasPrefix(key, operation_setting.ConfigName+"."):
			searchTouched = true
			searchFields[strings.TrimPrefix(key, operation_setting.ConfigName+".")] = value
		case key == "tool_price_setting.prices":
			pricesTouched = true
			if err := common.UnmarshalJsonStr(value, &pricesCandidate); err != nil {
				return fmt.Errorf("工具定价配置格式无效: %w", err)
			}
		}
	}
	if !searchTouched && !pricesTouched {
		return nil
	}
	candidate := operation_setting.GetSearchSetting()
	if len(searchFields) > 0 {
		// 对私有副本应用候选值，不触碰已注册的全局配置模块。
		if err := config.UpdateConfigFromMap(&candidate, searchFields); err != nil {
			return err
		}
	}
	exists := operation_setting.HasToolPrice
	if pricesTouched {
		overrides := pricesCandidate
		if overrides == nil {
			overrides = map[string]float64{}
		}
		exists = func(toolName string) bool {
			return operation_setting.ToolPriceExistsIn(overrides, toolName)
		}
	}
	return operation_setting.ValidateSearchSettingSnapshotWith(candidate, exists)
}

// diagnoseSearchSettingConfig 在启动加载存量配置后做一次诊断。老配置可能不满足
// 新校验（例如 searxng 在链中却未填 endpoint），诊断只记录错误日志，不阻断启动；
// 运行时由各校验兜底显式失败。
func diagnoseSearchSettingConfig() {
	settings := operation_setting.GetSearchSetting()
	if err := operation_setting.ValidateSearchSettingSnapshot(settings); err != nil {
		common.SysError("search_setting diagnostic: " + err.Error())
	}
}
