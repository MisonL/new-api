package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/gemini"
	"github.com/QuantumNous/new-api/relay/channel/ollama"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type OpenAIModel struct {
	ID         string         `json:"id"`
	Object     string         `json:"object"`
	Created    int64          `json:"created"`
	OwnedBy    string         `json:"owned_by"`
	Metadata   map[string]any `json:"metadata,omitempty"`
	Permission []struct {
		ID                 string `json:"id"`
		Object             string `json:"object"`
		Created            int64  `json:"created"`
		AllowCreateEngine  bool   `json:"allow_create_engine"`
		AllowSampling      bool   `json:"allow_sampling"`
		AllowLogprobs      bool   `json:"allow_logprobs"`
		AllowSearchIndices bool   `json:"allow_search_indices"`
		AllowView          bool   `json:"allow_view"`
		AllowFineTuning    bool   `json:"allow_fine_tuning"`
		Organization       string `json:"organization"`
		Group              string `json:"group"`
		IsBlocking         bool   `json:"is_blocking"`
	} `json:"permission"`
	Root   string `json:"root"`
	Parent string `json:"parent"`
}

type OpenAIModelsResponse struct {
	Data    []OpenAIModel `json:"data"`
	Success bool          `json:"success"`
}

func parseStatusFilter(statusParam string) int {
	switch strings.ToLower(statusParam) {
	case "enabled", "1":
		return common.ChannelStatusEnabled
	case "disabled", "0":
		return 0
	default:
		return -1
	}
}

func clearChannelInfo(channel *model.Channel) {
	if channel.ChannelInfo.IsMultiKey {
		channel.ChannelInfo.MultiKeyDisabledReason = nil
		channel.ChannelInfo.MultiKeyDisabledTime = nil
	}
}

func applyChannelStatusFilter(query *gorm.DB, statusFilter int) *gorm.DB {
	if statusFilter == common.ChannelStatusEnabled {
		return query.Where("status = ?", common.ChannelStatusEnabled)
	}
	if statusFilter == 0 {
		return query.Where("status != ?", common.ChannelStatusEnabled)
	}
	return query
}

func buildChannelListQuery(group string, statusFilter int, typeFilter int) *gorm.DB {
	query := model.DB.Model(&model.Channel{})
	query = model.ApplyChannelGroupFilter(query, group)
	query = applyChannelStatusFilter(query, statusFilter)
	if typeFilter >= 0 {
		query = query.Where("type = ?", typeFilter)
	}
	return query
}

func GetAllChannels(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	channelData := make([]*model.Channel, 0)
	idSort, _ := strconv.ParseBool(c.Query("id_sort"))
	sortOptions := model.NewChannelSortOptions(c.Query("sort_by"), c.Query("sort_order"), idSort)
	enableTagMode, _ := strconv.ParseBool(c.Query("tag_mode"))
	groupFilter := model.NormalizeChannelGroupFilter(c.Query("group"))
	statusParam := c.Query("status")
	// statusFilter: -1 all, 1 enabled, 0 disabled (include auto & manual)
	statusFilter := parseStatusFilter(statusParam)
	// type filter
	typeStr := c.Query("type")
	typeFilter := -1
	if typeStr != "" {
		if t, err := strconv.Atoi(typeStr); err == nil {
			typeFilter = t
		}
	}

	var total int64

	if enableTagMode {
		tags, err := model.GetPaginatedChannelTags(buildChannelListQuery(groupFilter, statusFilter, typeFilter), pageInfo.GetStartIdx(), pageInfo.GetPageSize())
		if err != nil {
			common.SysError("failed to get paginated tags: " + err.Error())
			c.JSON(http.StatusOK, gin.H{"success": false, "message": "获取标签失败，请稍后重试"})
			return
		}
		total, err = model.CountChannelTags(buildChannelListQuery(groupFilter, statusFilter, typeFilter))
		if err != nil {
			common.SysError("failed to count tags: " + err.Error())
			c.JSON(http.StatusOK, gin.H{"success": false, "message": "获取标签数量失败，请稍后重试"})
			return
		}
		tagValues := make([]string, 0, len(tags))
		for _, tag := range tags {
			if tag == nil || *tag == "" {
				continue
			}
			tagValues = append(tagValues, *tag)
		}
		// 同页所有标签的渠道一次查回再按标签聚合。逐个标签查询会随
		// page_size 线性放大往返次数（100 个标签就是 100 次查询加 100 次
		// 排序）；聚合顺序仍按标签页序、组内按排序键，与原逐标签查询一致。
		if len(tagValues) > 0 {
			var tagChannels []*model.Channel
			err := sortOptions.Apply(buildChannelListQuery(groupFilter, statusFilter, typeFilter).Where("tag IN ?", tagValues)).
				Omit("key").
				Find(&tagChannels).Error
			if err != nil {
				common.SysError("failed to get channels by tag: " + err.Error())
				c.JSON(http.StatusOK, gin.H{"success": false, "message": "获取标签渠道失败，请稍后重试"})
				return
			}
			channelsByTag := make(map[string][]*model.Channel, len(tagValues))
			for _, channel := range tagChannels {
				if channel.Tag == nil {
					continue
				}
				channelsByTag[*channel.Tag] = append(channelsByTag[*channel.Tag], channel)
			}
			for _, tag := range tagValues {
				channelData = append(channelData, channelsByTag[tag]...)
			}
		}
	} else {
		if err := buildChannelListQuery(groupFilter, statusFilter, typeFilter).Count(&total).Error; err != nil {
			common.SysError("failed to count channels: " + err.Error())
			c.JSON(http.StatusOK, gin.H{"success": false, "message": "获取渠道数量失败，请稍后重试"})
			return
		}

		err := sortOptions.Apply(buildChannelListQuery(groupFilter, statusFilter, typeFilter)).
			Limit(pageInfo.GetPageSize()).
			Offset(pageInfo.GetStartIdx()).
			Omit("key").
			Find(&channelData).Error
		if err != nil {
			common.SysError("failed to get channels: " + err.Error())
			c.JSON(http.StatusOK, gin.H{"success": false, "message": "获取渠道列表失败，请稍后重试"})
			return
		}
	}

	for _, datum := range channelData {
		clearChannelInfo(datum)
	}

	countQuery := buildChannelListQuery(groupFilter, statusFilter, -1)
	var results []struct {
		Type  int64
		Count int64
	}
	if err := countQuery.Select("type, count(*) as count").Group("type").Find(&results).Error; err != nil {
		common.SysError("failed to count channel types: " + err.Error())
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "获取渠道类型统计失败，请稍后重试"})
		return
	}
	typeCounts := make(map[int64]int64)
	for _, r := range results {
		typeCounts[r.Type] = r.Count
	}
	common.ApiSuccess(c, gin.H{
		"items":       channelData,
		"total":       total,
		"page":        pageInfo.GetPage(),
		"page_size":   pageInfo.GetPageSize(),
		"type_counts": typeCounts,
	})
	return
}

func GetTopChannelPriorities(c *gin.Context) {
	channels, err := model.GetTopChannelPriorities()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, channels)
}

func GetTopChannelPinOrders(c *gin.Context) {
	channels, err := model.GetTopChannelPinOrders()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, channels)
}

func buildFetchModelsHeaders(channel *model.Channel, key string) (http.Header, error) {
	var headers http.Header
	switch channel.Type {
	case constant.ChannelTypeAnthropic:
		headers = GetClaudeAuthHeader(key)
	default:
		headers = GetAuthHeader(key)
	}

	return service.BuildChannelRuntimeRequestHeaders(channel, key, headers)
}

func buildOllamaRuntimeHeaders(c *gin.Context, channel *model.Channel, key string) (http.Header, bool) {
	headers, err := service.BuildChannelRuntimeRequestHeaders(channel, key, http.Header{})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": fmt.Sprintf("构建请求头配置失败: %s", err.Error()),
		})
		return nil, false
	}
	return headers, true
}

func FetchUpstreamModels(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}

	channel, err := model.GetChannelById(id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	ids, err := fetchChannelUpstreamModelIDs(channel)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": fmt.Sprintf("获取模型列表失败: %s", err.Error()),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    ids,
	})
}

func FixChannelsAbilities(c *gin.Context) {
	success, fails, err := model.FixAbility()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"success": success,
			"fails":   fails,
		},
	})
}

func SearchChannels(c *gin.Context) {
	keyword := c.Query("keyword")
	group := c.Query("group")
	modelKeyword := c.Query("model")
	statusParam := c.Query("status")
	statusFilter := parseStatusFilter(statusParam)
	idSort, _ := strconv.ParseBool(c.Query("id_sort"))
	sortOptions := model.NewChannelSortOptions(c.Query("sort_by"), c.Query("sort_order"), idSort)
	enableTagMode, _ := strconv.ParseBool(c.Query("tag_mode"))
	channelData := make([]*model.Channel, 0)
	if enableTagMode {
		tags, err := model.SearchTags(keyword, group, modelKeyword, idSort)
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
		if len(tags) > 0 {
			tagValues := make([]string, 0, len(tags))
			for _, tag := range tags {
				if tag != nil && *tag != "" {
					tagValues = append(tagValues, *tag)
				}
			}
			if len(tagValues) > 0 {
				// 与 GetAllChannels 的 tag 模式相同：一次查回全部匹配渠道再按
				// 标签聚合，避免每个标签一次查询。
				var tagChannels []*model.Channel
				query := buildChannelListQuery(group, -1, -1).Where("tag IN ?", tagValues)
				query = model.ApplyChannelSearchFilters(query, keyword, "", modelKeyword)
				err := sortOptions.Apply(query).
					Omit("key").
					Find(&tagChannels).Error
				if err != nil {
					c.JSON(http.StatusOK, gin.H{
						"success": false,
						"message": err.Error(),
					})
					return
				}
				channelsByTag := make(map[string][]*model.Channel, len(tagValues))
				for _, channel := range tagChannels {
					if channel.Tag == nil {
						continue
					}
					channelsByTag[*channel.Tag] = append(channelsByTag[*channel.Tag], channel)
				}
				for _, tag := range tagValues {
					channelData = append(channelData, channelsByTag[tag]...)
				}
			}
		}
	} else {
		channels, err := model.SearchChannels(keyword, group, modelKeyword, idSort, sortOptions)
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
		channelData = channels
	}

	if statusFilter == common.ChannelStatusEnabled || statusFilter == 0 {
		filtered := make([]*model.Channel, 0, len(channelData))
		for _, ch := range channelData {
			if statusFilter == common.ChannelStatusEnabled && ch.Status != common.ChannelStatusEnabled {
				continue
			}
			if statusFilter == 0 && ch.Status == common.ChannelStatusEnabled {
				continue
			}
			filtered = append(filtered, ch)
		}
		channelData = filtered
	}

	// calculate type counts for search results
	typeCounts := make(map[int64]int64)
	for _, channel := range channelData {
		typeCounts[int64(channel.Type)]++
	}

	typeParam := c.Query("type")
	typeFilter := -1
	if typeParam != "" {
		if tp, err := strconv.Atoi(typeParam); err == nil {
			typeFilter = tp
		}
	}

	if typeFilter >= 0 {
		filtered := make([]*model.Channel, 0, len(channelData))
		for _, ch := range channelData {
			if ch.Type == typeFilter {
				filtered = append(filtered, ch)
			}
		}
		channelData = filtered
	}

	page, _ := strconv.Atoi(c.DefaultQuery("p", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	// 与 common.GetPageQuery 一致：单页上限 100。这里没走它，此前
	// page_size 可以任意大，管理员一次请求就能把整表序列化返回。
	if pageSize > 100 {
		pageSize = 100
	}

	total := len(channelData)
	startIdx := (page - 1) * pageSize
	if startIdx > total {
		startIdx = total
	}
	endIdx := startIdx + pageSize
	if endIdx > total {
		endIdx = total
	}

	pagedData := channelData[startIdx:endIdx]

	for _, datum := range pagedData {
		clearChannelInfo(datum)
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"items":       pagedData,
			"total":       total,
			"type_counts": typeCounts,
		},
	})
	return
}

func GetChannel(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	channel, err := model.GetChannelById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if channel != nil {
		clearChannelInfo(channel)
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    channel,
	})
	return
}

// GetChannelKey 获取渠道密钥（需要通过安全验证中间件）
// 此函数依赖 SecureVerificationRequired 中间件，确保用户已通过安全验证
func GetChannelKey(c *gin.Context) {
	userId := c.GetInt("id")
	channelId, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, fmt.Errorf("渠道ID格式错误: %v", err))
		return
	}

	// 获取渠道信息（包含密钥）
	channel, err := model.GetChannelById(channelId, true)
	if err != nil {
		common.ApiError(c, fmt.Errorf("获取渠道信息失败: %v", err))
		return
	}

	if channel == nil {
		common.ApiError(c, fmt.Errorf("渠道不存在"))
		return
	}

	// 记录操作日志
	model.RecordLog(userId, model.LogTypeSystem, fmt.Sprintf("查看渠道密钥信息 (渠道ID: %d)", channelId))

	// 返回渠道密钥
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "获取成功",
		"data": map[string]interface{}{
			"key": channel.Key,
		},
	})
}

// validateTwoFactorAuth 统一的2FA验证函数
func validateTwoFactorAuth(twoFA *model.TwoFA, code string) bool {
	// 尝试验证TOTP
	if cleanCode, err := common.ValidateNumericCode(code); err == nil {
		if isValid, _ := twoFA.ValidateTOTPAndUpdateUsage(cleanCode); isValid {
			return true
		}
	}

	// 尝试验证备用码
	if isValid, err := twoFA.ValidateBackupCodeAndUpdateUsage(code); err == nil && isValid {
		return true
	}

	return false
}

func validateHeaderProfileStrategy(strategy *dto.HeaderProfileStrategy) error {
	if strategy == nil || !strategy.Enabled {
		return nil
	}

	normalizedProfileIDs := make([]string, 0, len(strategy.SelectedProfileIDs))
	seenProfileIDs := map[string]struct{}{}
	for _, profileID := range strategy.SelectedProfileIDs {
		profileID = strings.TrimSpace(profileID)
		if profileID == "" {
			continue
		}
		if _, exists := seenProfileIDs[profileID]; exists {
			continue
		}
		seenProfileIDs[profileID] = struct{}{}
		normalizedProfileIDs = append(normalizedProfileIDs, profileID)
	}
	strategy.SelectedProfileIDs = normalizedProfileIDs
	if strings.TrimSpace(string(strategy.Mode)) == "" {
		strategy.Mode = dto.HeaderProfileModeFixed
	}

	switch strategy.Mode {
	case dto.HeaderProfileModeFixed:
		if len(strategy.SelectedProfileIDs) != 1 {
			return fmt.Errorf("header_profile_strategy mode=fixed 时必须且只能选择 1 个 selected_profile_ids")
		}
	case dto.HeaderProfileModeRoundRobin, dto.HeaderProfileModeRandom:
		if len(strategy.SelectedProfileIDs) < 1 {
			return fmt.Errorf("header_profile_strategy mode=%s 时至少需要 1 个 selected_profile_ids", strategy.Mode)
		}
	default:
		return fmt.Errorf("header_profile_strategy mode 非法: %s", strategy.Mode)
	}

	if err := validateHeaderProfileStrategySnapshots(strategy); err != nil {
		return err
	}

	return nil
}

func validateHeaderProfileStrategySnapshots(strategy *dto.HeaderProfileStrategy) error {
	selectedIDs := make(map[string]struct{}, len(strategy.SelectedProfileIDs))
	for _, profileID := range strategy.SelectedProfileIDs {
		selectedIDs[profileID] = struct{}{}
	}

	profileMap := make(map[string]dto.HeaderProfile, len(strategy.Profiles))
	for _, profile := range strategy.Profiles {
		profile.ID = strings.TrimSpace(profile.ID)
		if profile.ID == "" {
			continue
		}
		if _, selected := selectedIDs[profile.ID]; !selected {
			continue
		}
		normalizedHeaders, err := dto.NormalizeHeaderProfileHeaders(profile.Headers)
		if err != nil {
			return fmt.Errorf("header_profile_strategy profile %s %w", profile.ID, err)
		}
		if len(normalizedHeaders) == 0 {
			return fmt.Errorf("header_profile_strategy profile %s headers 不能为空", profile.ID)
		}
		profile.Headers = normalizedHeaders
		if err := dto.ValidateHeaderProfileVersionMeta(profile); err != nil {
			return fmt.Errorf("header_profile_strategy profile %s %s", profile.ID, err.Error())
		}
		profileMap[profile.ID] = profile
	}

	strategy.Profiles = make([]dto.HeaderProfile, 0, len(strategy.SelectedProfileIDs))
	for _, profileID := range strategy.SelectedProfileIDs {
		if profile, exists := profileMap[profileID]; exists {
			strategy.Profiles = append(strategy.Profiles, profile)
		}
	}

	for _, profileID := range strategy.SelectedProfileIDs {
		if _, exists := profileMap[profileID]; exists {
			continue
		}
		if _, exists := dto.ResolveHeaderProfile(profileID, nil); exists {
			continue
		}
		return fmt.Errorf("header_profile_strategy 选择的 Profile 不存在或缺少快照: %s", profileID)
	}
	return nil
}

// validateChannelOtherSettingsContent 校验 other_settings 的内容：tool_loss_policy、
// header profile 策略与透传、header_policy_mode、UA 策略、request_body_limit，
// 以及 OpenAI 渠道的 responses compact 两条参数——与保存路径在归一化前做的
// 判定一致。channelType 只影响 OpenAI 专有的两条：非 OpenAI 渠道在保存路径
// 上会先被 normalizeResponsesCompactSettingsForChannel 清掉这两组辅助字段，
// 从不校验。
//
// 它不是纯函数：validateHeaderProfileStrategy 会把 selected_profile_ids、mode
// 与 profile 快照规整进传入的 settings（只在内存里）。保存路径随后把归一化
// 结果写回 channel.OtherSettings；复制路径传的是新反序列化出的局部副本、不
// 写回 channel，被复制的行保持逐字段不变。
func validateChannelOtherSettingsContent(channelType int, settings *dto.ChannelOtherSettings, passedHeaders map[string]struct{}) error {
	if settings == nil {
		return nil
	}
	if err := settings.ValidateToolLossPolicy(); err != nil {
		return err
	}
	if err := validateHeaderProfileStrategy(settings.HeaderProfileStrategy); err != nil {
		return err
	}
	if err := validateHeaderProfilePassthrough(settings.HeaderProfileStrategy, passedHeaders); err != nil {
		return err
	}
	if _, err := normalizeOptionalHeaderPolicyModeForChannelSettings(settings.HeaderPolicyMode); err != nil {
		return err
	}
	if _, err := service.ResolveUserAgentStrategy(settings.UserAgentStrategy); err != nil {
		return err
	}
	if err := validateRequestBodyLimitForChannelSettings(settings); err != nil {
		return err
	}
	if channelType == constant.ChannelTypeOpenAI {
		if err := validateResponsesCompactAutoFallbackRetryInterval(settings); err != nil {
			return err
		}
		if err := validateResponsesRemoteCompactionFirstDataTimeout(settings); err != nil {
			return err
		}
	}
	return nil
}

func parseChannelOtherSettings(channel *model.Channel) (dto.ChannelOtherSettings, error) {
	settings := dto.ChannelOtherSettings{}
	if strings.TrimSpace(channel.OtherSettings) != "" {
		if err := common.UnmarshalJsonStr(channel.OtherSettings, &settings); err != nil {
			return settings, fmt.Errorf("渠道其他设置[settings] 格式错误：%s", err.Error())
		}
	}
	return settings, nil
}

func validateChannelOtherSettings(channel *model.Channel, passedHeaders map[string]struct{}) error {
	if channel == nil {
		return nil
	}

	settings, err := parseChannelOtherSettings(channel)
	if err != nil {
		return err
	}

	if err := validateChannelOtherSettingsContent(channel.Type, &settings, passedHeaders); err != nil {
		return err
	}

	mode, err := normalizeOptionalHeaderPolicyModeForChannelSettings(settings.HeaderPolicyMode)
	if err != nil {
		return err
	}
	settings.HeaderPolicyMode = mode

	strategy, err := normalizeUserAgentStrategyForStorage(settings.UserAgentStrategy)
	if err != nil {
		return err
	}
	settings.UserAgentStrategy = strategy
	if err := normalizeRequestBodyLimitForChannelSettings(&settings); err != nil {
		return err
	}
	normalizeResponsesCompactSettingsForChannel(channel.Type, &settings)
	if channel.Type == constant.ChannelTypeOpenAI {
		if err := validateResponsesCompactAutoFallbackRetryInterval(&settings); err != nil {
			return err
		}
		if err := validateResponsesRemoteCompactionFirstDataTimeout(&settings); err != nil {
			return err
		}
	}

	raw, err := common.Marshal(settings)
	if err != nil {
		return fmt.Errorf("渠道其他设置[settings] 格式错误：%s", err.Error())
	}
	channel.OtherSettings = string(raw)

	return nil
}

func validateRequestBodyLimitForChannelSettings(settings *dto.ChannelOtherSettings) error {
	if settings == nil || settings.RequestBodyLimit == nil {
		return nil
	}
	if settings.RequestBodyLimit.MaxBytes < 0 {
		return fmt.Errorf("request_body_limit.max_bytes 不能小于 0")
	}
	return nil
}

func normalizeRequestBodyLimitForChannelSettings(settings *dto.ChannelOtherSettings) error {
	if err := validateRequestBodyLimitForChannelSettings(settings); err != nil {
		return err
	}
	if settings == nil || settings.RequestBodyLimit == nil {
		return nil
	}
	if settings.RequestBodyLimit.MaxBytes == 0 {
		settings.RequestBodyLimit = nil
		return nil
	}
	settings.RequestBodyLimit.Source = strings.TrimSpace(settings.RequestBodyLimit.Source)
	settings.RequestBodyLimit.Reason = strings.TrimSpace(settings.RequestBodyLimit.Reason)
	return nil
}

func validateResponsesCompactAutoFallbackRetryInterval(settings *dto.ChannelOtherSettings) error {
	if settings == nil || settings.ResponsesCompactAutoFallbackRetryIntervalHours == 0 {
		return nil
	}
	hours := settings.ResponsesCompactAutoFallbackRetryIntervalHours
	if hours < dto.MinResponsesCompactAutoFallbackRetryIntervalHours ||
		hours > dto.MaxResponsesCompactAutoFallbackRetryIntervalHours {
		return fmt.Errorf(
			"responses compact 自动回退重试间隔必须在 %d 到 %d 小时之间",
			dto.MinResponsesCompactAutoFallbackRetryIntervalHours,
			dto.MaxResponsesCompactAutoFallbackRetryIntervalHours,
		)
	}
	return nil
}

func validateResponsesRemoteCompactionFirstDataTimeout(settings *dto.ChannelOtherSettings) error {
	if settings == nil || settings.ResponsesRemoteCompactionFirstDataTimeoutSeconds == 0 {
		return nil
	}
	seconds := settings.ResponsesRemoteCompactionFirstDataTimeoutSeconds
	if seconds < dto.MinResponsesRemoteCompactionFirstDataTimeoutSeconds ||
		seconds > dto.MaxResponsesRemoteCompactionFirstDataTimeoutSeconds {
		return fmt.Errorf(
			"remote compaction 首个 data 事件超时必须在 %d 到 %d 秒之间",
			dto.MinResponsesRemoteCompactionFirstDataTimeoutSeconds,
			dto.MaxResponsesRemoteCompactionFirstDataTimeoutSeconds,
		)
	}
	return nil
}

func normalizeOptionalHeaderPolicyModeForChannelSettings(raw dto.HeaderPolicyMode) (dto.HeaderPolicyMode, error) {
	mode := strings.TrimSpace(string(raw))
	if mode == "" {
		return "", nil
	}
	normalized, err := normalizeHeaderPolicyMode(mode)
	if err != nil {
		return "", err
	}
	return dto.HeaderPolicyMode(normalized), nil
}

// validateChannel 通用的渠道校验函数
func validateChannel(channel *model.Channel, isAdd bool) error {
	if err := validateChannelContent(channel, isAdd); err != nil {
		return err
	}

	// 校验期的归一化写回只属于保存路径：header_override 规整为规范 JSON，
	// other_settings 归一化后重写整列。复制路径不经过这里，被复制的行保持
	// 与源渠道逐字段一致。
	if channel.HeaderOverride != nil {
		headers, err := service.ValidateHeaderTemplate(*channel.HeaderOverride)
		if err != nil {
			return fmt.Errorf("header_override 格式错误：%w", err)
		}
		if headers == nil {
			channel.HeaderOverride = common.GetPointer("")
		} else if normalized, err := common.Marshal(headers); err != nil {
			return fmt.Errorf("header_override 格式错误：%w", err)
		} else {
			channel.HeaderOverride = common.GetPointer(string(normalized))
		}
	}
	passedHeaders, err := validateChannelParamOverride(channel)
	if err != nil {
		return err
	}
	if err := validateChannelOtherSettings(channel, passedHeaders); err != nil {
		return err
	}
	return nil
}

// validateChannelContent 校验渠道内容本身，不写回 channel 的任何一个字段：
// 类型、并发上限、模型映射、header_override 模板、channel setting、
// param_override 与 other_settings 内容，以及 VertexAI 部署地区与 Codex
// OAuth key 两项类型专属检查。新建/更新路径在 validateChannel 里先过这一关、
// 再把校验期归一化结果写回；复制路径直接以 isAdd=false 调用，与保存路径共用
// 同一套判定，同时保持被复制的行与源渠道逐字段一致。
func validateChannelContent(channel *model.Channel, isAdd bool) error {
	if channel == nil {
		return fmt.Errorf("channel cannot be empty")
	}
	if !constant.IsValidChannelType(channel.Type) {
		return fmt.Errorf("channel type is invalid: %d", channel.Type)
	}
	if channel.MaxConcurrency < 0 {
		return fmt.Errorf("max_concurrency 不能为负数")
	}
	if err := model.ValidateChannelModelMapping(channel.GetModelMapping()); err != nil {
		return fmt.Errorf("model_mapping 格式错误：%w", err)
	}
	if channel.HeaderOverride != nil {
		if _, err := service.ValidateHeaderTemplate(*channel.HeaderOverride); err != nil {
			return fmt.Errorf("header_override 格式错误：%w", err)
		}
	}

	// 校验 channel settings
	if err := channel.ValidateSettings(); err != nil {
		return fmt.Errorf("渠道额外设置[channel setting] 格式错误：%s", err.Error())
	}
	passedHeaders, err := validateChannelParamOverride(channel)
	if err != nil {
		return err
	}
	otherSettings, err := parseChannelOtherSettings(channel)
	if err != nil {
		return err
	}
	if err := validateChannelOtherSettingsContent(channel.Type, &otherSettings, passedHeaders); err != nil {
		return err
	}

	// 如果是添加操作，检查 channel 和 key 是否为空
	if isAdd {
		if channel.Key == "" {
			return fmt.Errorf("channel cannot be empty")
		}

		// 检查模型名称长度是否超过 255
		for _, m := range channel.GetModels() {
			if len(m) > 255 {
				return fmt.Errorf("模型名称过长: %s", m)
			}
		}
	}

	// VertexAI 特殊校验
	if channel.Type == constant.ChannelTypeVertexAi {
		if channel.Other == "" {
			return fmt.Errorf("部署地区不能为空")
		}

		regionMap, err := common.StrToMap(channel.Other)
		if err != nil {
			return fmt.Errorf("部署地区必须是标准的Json格式，例如{\"default\": \"us-central1\", \"region2\": \"us-east1\"}")
		}

		if regionMap["default"] == nil {
			return fmt.Errorf("部署地区必须包含default字段")
		}
		// 值必须全是字符串：请求时 GetModelRegion按字段取值，非字符串会在
		// 类型断言处 panic。校验层拦下来，不让渠道带着坏配置上线。
		for key, value := range regionMap {
			if _, ok := value.(string); !ok {
				return fmt.Errorf("部署地区 %s的值必须是字符串", key)
			}
		}
	}

	// Codex OAuth key validation (optional, only when JSON object is provided)
	if channel.Type == constant.ChannelTypeCodex {
		trimmedKey := strings.TrimSpace(channel.Key)
		if isAdd || trimmedKey != "" {
			if !strings.HasPrefix(trimmedKey, "{") {
				return fmt.Errorf("Codex key must be a valid JSON object")
			}
			var keyMap map[string]any
			if err := common.Unmarshal([]byte(trimmedKey), &keyMap); err != nil {
				return fmt.Errorf("Codex key must be a valid JSON object")
			}
			if v, ok := keyMap["access_token"]; !ok || v == nil || strings.TrimSpace(fmt.Sprintf("%v", v)) == "" {
				return fmt.Errorf("Codex key JSON must include access_token")
			}
			if v, ok := keyMap["account_id"]; !ok || v == nil || strings.TrimSpace(fmt.Sprintf("%v", v)) == "" {
				return fmt.Errorf("Codex key JSON must include account_id")
			}
		}
	}

	return nil
}

func RefreshCodexChannelCredential(c *gin.Context) {
	channelId, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, fmt.Errorf("invalid channel id: %w", err))
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()

	oauthKey, ch, err := service.RefreshCodexChannelCredential(ctx, channelId, service.CodexCredentialRefreshOptions{ResetCaches: true})
	if err != nil {
		common.SysError("failed to refresh codex channel credential: " + err.Error())
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "刷新凭证失败，请稍后重试"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "refreshed",
		"data": gin.H{
			"expires_at":   oauthKey.Expired,
			"last_refresh": oauthKey.LastRefresh,
			"account_id":   oauthKey.AccountID,
			"email":        oauthKey.Email,
			"channel_id":   ch.Id,
			"channel_type": ch.Type,
			"channel_name": ch.Name,
		},
	})
}

type AddChannelRequest struct {
	Mode                      string                `json:"mode"`
	MultiKeyMode              constant.MultiKeyMode `json:"multi_key_mode"`
	BatchAddSetKeyPrefix2Name bool                  `json:"batch_add_set_key_prefix_2_name"`
	Channel                   *model.Channel        `json:"channel"`
}

func getVertexArrayKeys(keys string) ([]string, error) {
	if keys == "" {
		return nil, nil
	}
	var keyArray []interface{}
	err := common.Unmarshal([]byte(keys), &keyArray)
	if err != nil {
		return nil, fmt.Errorf("批量添加 Vertex AI 必须使用标准的JsonArray格式，例如[{key1}, {key2}...]，请检查输入: %w", err)
	}
	cleanKeys := make([]string, 0, len(keyArray))
	for _, key := range keyArray {
		var keyStr string
		switch v := key.(type) {
		case string:
			keyStr = strings.TrimSpace(v)
		default:
			bytes, err := common.Marshal(v)
			if err != nil {
				return nil, fmt.Errorf("Vertex AI key JSON 编码失败: %w", err)
			}
			keyStr = string(bytes)
		}
		if keyStr != "" {
			cleanKeys = append(cleanKeys, keyStr)
		}
	}
	if len(cleanKeys) == 0 {
		return nil, fmt.Errorf("批量添加 Vertex AI 的 keys 不能为空")
	}
	return cleanKeys, nil
}

func AddChannel(c *gin.Context) {
	addChannelRequest := AddChannelRequest{}
	err := c.ShouldBindJSON(&addChannelRequest)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	// 使用统一的校验函数
	if err := validateChannel(addChannelRequest.Channel, true); err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	if model.IsChannelRoutingV2StrictWrites() &&
		(addChannelRequest.Channel.Priority != nil || addChannelRequest.Channel.Weight != nil) {
		common.ApiErrorMsg(c, "新路由模式下 priority/weight 已迁移到 route scope，请先创建渠道，再使用 /api/channel-route-scopes 配置")
		return
	}

	addChannelRequest.Channel.CreatedTime = common.GetTimestamp()
	keys := make([]string, 0)
	switch addChannelRequest.Mode {
	case "multi_to_single":
		addChannelRequest.Channel.ChannelInfo.IsMultiKey = true
		addChannelRequest.Channel.ChannelInfo.MultiKeyMode = addChannelRequest.MultiKeyMode
		if addChannelRequest.Channel.Type == constant.ChannelTypeVertexAi && addChannelRequest.Channel.GetOtherSettings().VertexKeyType != dto.VertexKeyTypeAPIKey {
			array, err := getVertexArrayKeys(addChannelRequest.Channel.Key)
			if err != nil {
				c.JSON(http.StatusOK, gin.H{
					"success": false,
					"message": err.Error(),
				})
				return
			}
			addChannelRequest.Channel.ChannelInfo.MultiKeySize = len(array)
			addChannelRequest.Channel.Key = strings.Join(array, "\n")
		} else {
			cleanKeys := make([]string, 0)
			for _, key := range strings.Split(addChannelRequest.Channel.Key, "\n") {
				if key == "" {
					continue
				}
				key = strings.TrimSpace(key)
				cleanKeys = append(cleanKeys, key)
			}
			addChannelRequest.Channel.ChannelInfo.MultiKeySize = len(cleanKeys)
			addChannelRequest.Channel.Key = strings.Join(cleanKeys, "\n")
		}
		keys = []string{addChannelRequest.Channel.Key}
	case "batch":
		if addChannelRequest.Channel.Type == constant.ChannelTypeVertexAi && addChannelRequest.Channel.GetOtherSettings().VertexKeyType != dto.VertexKeyTypeAPIKey {
			// multi json
			keys, err = getVertexArrayKeys(addChannelRequest.Channel.Key)
			if err != nil {
				c.JSON(http.StatusOK, gin.H{
					"success": false,
					"message": err.Error(),
				})
				return
			}
		} else {
			keys = strings.Split(addChannelRequest.Channel.Key, "\n")
		}
	case "single":
		keys = []string{addChannelRequest.Channel.Key}
	default:
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "不支持的添加模式",
		})
		return
	}

	channels := make([]model.Channel, 0, len(keys))
	for _, key := range keys {
		if key == "" {
			continue
		}
		localChannel := addChannelRequest.Channel
		localChannel.Key = key
		if addChannelRequest.BatchAddSetKeyPrefix2Name && len(keys) > 1 {
			keyPrefix := localChannel.Key
			if len(localChannel.Key) > 8 {
				keyPrefix = localChannel.Key[:8]
			}
			localChannel.Name = fmt.Sprintf("%s %s", localChannel.Name, keyPrefix)
		}
		channels = append(channels, *localChannel)
	}
	err = model.BatchInsertChannels(channels)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	service.ResetProxyClientCache()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func DeleteChannel(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	channel := model.Channel{Id: id}
	err := channel.Delete()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func DeleteDisabledChannel(c *gin.Context) {
	rows, err := model.DeleteDisabledChannel()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    rows,
	})
	return
}

type ChannelTag struct {
	Tag            string  `json:"tag"`
	NewTag         *string `json:"new_tag"`
	Priority       *int64  `json:"priority"`
	Weight         *uint   `json:"weight"`
	ModelMapping   *string `json:"model_mapping"`
	Models         *string `json:"models"`
	Groups         *string `json:"groups"`
	ParamOverride  *string `json:"param_override"`
	HeaderOverride *string `json:"header_override"`
}

func DisableTagChannels(c *gin.Context) {
	channelTag := ChannelTag{}
	err := c.ShouldBindJSON(&channelTag)
	if err != nil || channelTag.Tag == "" {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "参数错误",
		})
		return
	}
	err = model.DisableChannelByTagWithActor(channelTag.Tag, model.ChannelStatusActor{
		AdminID:       c.GetInt("id"),
		AdminUsername: c.GetString("username"),
		Source:        "tag_disable",
	})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func EnableTagChannels(c *gin.Context) {
	channelTag := ChannelTag{}
	err := c.ShouldBindJSON(&channelTag)
	if err != nil || channelTag.Tag == "" {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "参数错误",
		})
		return
	}
	err = model.EnableChannelByTagWithActor(channelTag.Tag, model.ChannelStatusActor{
		AdminID:       c.GetInt("id"),
		AdminUsername: c.GetString("username"),
		Source:        "tag_enable",
	})
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func EditTagChannels(c *gin.Context) {
	channelTag := ChannelTag{}
	err := c.ShouldBindJSON(&channelTag)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "参数错误",
		})
		return
	}
	if channelTag.Tag == "" {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "tag不能为空",
		})
		return
	}
	if model.IsChannelRoutingV2StrictWrites() && (channelTag.Priority != nil || channelTag.Weight != nil) {
		common.ApiErrorMsg(c, "新路由模式下 priority/weight 已迁移到 route scope，请使用 /api/channel-route-scopes")
		return
	}
	if channelTag.ParamOverride != nil {
		trimmed := strings.TrimSpace(*channelTag.ParamOverride)
		var payload any
		if trimmed != "" && common.Unmarshal([]byte(trimmed), &payload) != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "参数覆盖必须是合法的 JSON 格式",
			})
			return
		}
		channelTag.ParamOverride = common.GetPointer[string](trimmed)
	}
	if channelTag.HeaderOverride != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "标签请求头策略已迁移到专用接口，请使用 /api/channel/tag-policy",
		})
		return
	}
	if channelTag.ModelMapping != nil {
		if err := model.ValidateChannelModelMapping(*channelTag.ModelMapping); err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": fmt.Sprintf("model_mapping 格式错误：%s", err.Error()),
			})
			return
		}
	}
	err = model.EditChannelByTag(channelTag.Tag, channelTag.NewTag, channelTag.ModelMapping, channelTag.Models, channelTag.Groups, channelTag.Priority, channelTag.Weight, channelTag.ParamOverride, nil)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

type ChannelBatch struct {
	Ids []int   `json:"ids"`
	Tag *string `json:"tag"`
}

// maxChannelBatchIds bounds a batch id list. The /api group only has the
// 128MB ingress backstop, which is far too large for an int array: an
// unbounded list makes BatchDeleteChannels open a transaction and issue
// thousands of chunked statements, and BatchSetChannelTag build one
// unbounded IN clause. The admin UI selects ids from a paginated table, so
// this ceiling is far above any real selection.
const maxChannelBatchIds = 1000

func DeleteChannelBatch(c *gin.Context) {
	channelBatch := ChannelBatch{}
	err := c.ShouldBindJSON(&channelBatch)
	if err != nil || len(channelBatch.Ids) == 0 {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "参数错误",
		})
		return
	}
	if len(channelBatch.Ids) > maxChannelBatchIds {
		common.ApiErrorI18n(c, i18n.MsgBatchTooMany, map[string]any{"Max": maxChannelBatchIds})
		return
	}
	err = model.BatchDeleteChannels(channelBatch.Ids)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    len(channelBatch.Ids),
	})
	return
}

type PatchChannel struct {
	model.Channel
	MultiKeyMode *string `json:"multi_key_mode"`
	KeyMode      *string `json:"key_mode"` // 多key模式下密钥覆盖或者追加
}

type ChannelPriorityUpdate struct {
	Id       int    `json:"id"`
	Priority *int64 `json:"priority"`
}

const maxUpdateChannelBodyBytes = int64(16 << 20)

func isOnlyChannelUpdate(fields map[string]common.RawMessage, names ...string) bool {
	if len(fields) != len(names)+1 {
		return false
	}
	_, hasID := fields["id"]
	if !hasID {
		return false
	}
	for _, name := range names {
		if _, ok := fields[name]; !ok {
			return false
		}
	}
	return true
}

func mergeChannelInfoUpdate(original model.ChannelInfo, update model.ChannelInfo, raw common.RawMessage) (model.ChannelInfo, error) {
	var fields map[string]common.RawMessage
	if err := common.Unmarshal(raw, &fields); err != nil {
		return original, err
	}
	merged := original
	if _, ok := fields["is_multi_key"]; ok {
		merged.IsMultiKey = update.IsMultiKey
	}
	if _, ok := fields["multi_key_size"]; ok {
		merged.MultiKeySize = update.MultiKeySize
	}
	if _, ok := fields["multi_key_status_list"]; ok {
		merged.MultiKeyStatusList = update.MultiKeyStatusList
	}
	if _, ok := fields["multi_key_disabled_reason"]; ok {
		merged.MultiKeyDisabledReason = update.MultiKeyDisabledReason
	}
	if _, ok := fields["multi_key_disabled_time"]; ok {
		merged.MultiKeyDisabledTime = update.MultiKeyDisabledTime
	}
	if _, ok := fields["multi_key_polling_index"]; ok {
		merged.MultiKeyPollingIndex = update.MultiKeyPollingIndex
	}
	if _, ok := fields["multi_key_mode"]; ok {
		merged.MultiKeyMode = update.MultiKeyMode
	}
	return merged, nil
}

func updateChannelScalarFields(channel PatchChannel, fields map[string]common.RawMessage) (bool, error) {
	if model.IsChannelRoutingV2StrictWrites() && (isOnlyChannelUpdate(fields, "priority") || isOnlyChannelUpdate(fields, "weight")) {
		return true, errors.New("新路由模式下 priority/weight 已迁移到 route scope，请使用 /api/channel-route-scopes")
	}
	switch {
	case isOnlyChannelUpdate(fields, "priority"):
		return true, model.DB.Transaction(func(tx *gorm.DB) error {
			if err := tx.Model(&model.Channel{}).
				Where("id = ?", channel.Id).
				Select("priority").
				Update("priority", channel.Priority).Error; err != nil {
				return err
			}
			return tx.Model(&model.Ability{}).
				Where("channel_id = ?", channel.Id).
				Select("priority").
				Update("priority", channel.Priority).Error
		})
	case isOnlyChannelUpdate(fields, "weight"):
		return true, model.DB.Transaction(func(tx *gorm.DB) error {
			weight := uint(0)
			if channel.Weight != nil {
				weight = *channel.Weight
			}
			if err := tx.Model(&model.Channel{}).
				Where("id = ?", channel.Id).
				Select("weight").
				Update("weight", weight).Error; err != nil {
				return err
			}
			return tx.Model(&model.Ability{}).
				Where("channel_id = ?", channel.Id).
				Select("weight").
				Update("weight", weight).Error
		})
	case isOnlyChannelUpdate(fields, "channel_info"):
		origin, err := model.GetChannelById(channel.Id, true)
		if err != nil {
			return true, err
		}
		merged, err := mergeChannelInfoUpdate(origin.ChannelInfo, channel.ChannelInfo, fields["channel_info"])
		if err != nil {
			return true, err
		}
		return true, model.DB.Model(&model.Channel{}).
			Where("id = ?", channel.Id).
			Select("channel_info").
			Update("channel_info", merged).Error
	default:
		return false, nil
	}
}

func UpdateChannel(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxUpdateChannelBodyBytes)
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "请求体过大",
			})
			return
		}
		common.ApiError(c, err)
		return
	}
	var fields map[string]common.RawMessage
	if err := common.Unmarshal(body, &fields); err != nil {
		common.ApiError(c, err)
		return
	}
	channel := PatchChannel{}
	if err := common.Unmarshal(body, &channel); err != nil {
		common.ApiError(c, err)
		return
	}
	if c.GetInt("role") < common.RoleRootUser {
		for _, sensitive := range []string{"base_url", "key", "proxy"} {
			if _, ok := fields[sensitive]; ok {
				c.JSON(http.StatusOK, gin.H{"success": false, "message": "仅 Root用户可修改渠道上游地址、密钥或代理"})
				return
			}
		}
	}

	if model.IsChannelRoutingV2StrictWrites() {
		if _, hasPriority := fields["priority"]; hasPriority {
			common.ApiErrorMsg(c, "新路由模式下 priority 已迁移到 route scope，请使用 /api/channel-route-scopes")
			return
		}
		if _, hasWeight := fields["weight"]; hasWeight {
			common.ApiErrorMsg(c, "新路由模式下 weight 已迁移到 route scope，请使用 /api/channel-route-scopes")
			return
		}
	}
	if isOnlyChannelUpdate(fields, "status") {
		originChannel, err := model.GetChannelById(channel.Id, true)
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
		if originChannel.Status != channel.Status {
			if ok := model.UpdateChannelStatusWithActor(channel.Id, "", channel.Status, "", model.ChannelStatusActor{
				AdminID:       c.GetInt("id"),
				AdminUsername: c.GetString("username"),
				Source:        "channel_update",
			}); !ok {
				c.JSON(http.StatusOK, gin.H{
					"success": false,
					"message": "更新渠道状态失败",
				})
				return
			}
		}
		updatedChannel, err := model.GetChannelById(channel.Id, false)
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
		service.ResetProxyClientCache()
		clearChannelInfo(updatedChannel)
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
			"data":    updatedChannel,
		})
		return
	}
	if handled, err := updateChannelScalarFields(channel, fields); handled {
		if err != nil {
			common.ApiError(c, err)
			return
		}
		model.InitChannelCache()
		service.ResetProxyClientCache()
		updatedChannel, err := model.GetChannelById(channel.Id, false)
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
		clearChannelInfo(updatedChannel)
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
			"data":    updatedChannel,
		})
		return
	}
	rawOtherSettings := channel.OtherSettings

	// 使用统一的校验函数
	if err := validateChannel(&channel.Channel, false); err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	responsesCompactAutoFallbackExplicitlySet := responsesCompactAutoFallbackMetadataExplicitlySet(rawOtherSettings)
	// Preserve existing ChannelInfo to ensure multi-key channels keep correct state even if the client does not send ChannelInfo in the request.
	originChannel, err := model.GetChannelById(channel.Id, true)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	// Always copy the original ChannelInfo so that fields like IsMultiKey and MultiKeySize are retained.
	channel.ChannelInfo = originChannel.ChannelInfo

	// If the request explicitly specifies a new MultiKeyMode, apply it on top of the original info.
	if channel.MultiKeyMode != nil && *channel.MultiKeyMode != "" {
		channel.ChannelInfo.MultiKeyMode = constant.MultiKeyMode(*channel.MultiKeyMode)
	}
	resetResponsesCompactAutoFallbackOnModeChange(&channel.Channel, originChannel, responsesCompactAutoFallbackExplicitlySet)
	preserveResponsesCapabilityRegistryOnUpdate(&channel.Channel, originChannel)

	// 处理多key模式下的密钥追加/覆盖逻辑
	if channel.KeyMode != nil && channel.ChannelInfo.IsMultiKey {
		switch *channel.KeyMode {
		case "append":
			// 追加模式：将新密钥添加到现有密钥列表
			if originChannel.Key != "" {
				var newKeys []string
				var existingKeys []string

				// 解析现有密钥
				if strings.HasPrefix(strings.TrimSpace(originChannel.Key), "[") {
					// JSON 数组格式
					var arr []common.RawMessage
					if err := common.Unmarshal([]byte(strings.TrimSpace(originChannel.Key)), &arr); err == nil {
						existingKeys = make([]string, len(arr))
						for i, v := range arr {
							existingKeys[i] = string(v)
						}
					}
				} else {
					// 换行分隔格式
					existingKeys = strings.Split(strings.Trim(originChannel.Key, "\n"), "\n")
				}

				// 处理 Vertex AI 的特殊情况
				if channel.Type == constant.ChannelTypeVertexAi && channel.GetOtherSettings().VertexKeyType != dto.VertexKeyTypeAPIKey {
					// 尝试解析新密钥为JSON数组
					if strings.HasPrefix(strings.TrimSpace(channel.Key), "[") {
						array, err := getVertexArrayKeys(channel.Key)
						if err != nil {
							c.JSON(http.StatusOK, gin.H{
								"success": false,
								"message": "追加密钥解析失败: " + err.Error(),
							})
							return
						}
						newKeys = array
					} else {
						// 单个JSON密钥
						newKeys = []string{channel.Key}
					}
				} else {
					// 普通渠道的处理
					inputKeys := strings.Split(channel.Key, "\n")
					for _, key := range inputKeys {
						key = strings.TrimSpace(key)
						if key != "" {
							newKeys = append(newKeys, key)
						}
					}
				}

				seen := make(map[string]struct{}, len(existingKeys)+len(newKeys))
				for _, key := range existingKeys {
					normalized := strings.TrimSpace(key)
					if normalized == "" {
						continue
					}
					seen[normalized] = struct{}{}
				}
				dedupedNewKeys := make([]string, 0, len(newKeys))
				for _, key := range newKeys {
					normalized := strings.TrimSpace(key)
					if normalized == "" {
						continue
					}
					if _, ok := seen[normalized]; ok {
						continue
					}
					seen[normalized] = struct{}{}
					dedupedNewKeys = append(dedupedNewKeys, normalized)
				}

				allKeys := append(existingKeys, dedupedNewKeys...)
				channel.Key = strings.Join(allKeys, "\n")
			}
		case "replace":
			// 覆盖模式：直接使用新密钥（默认行为，不需要特殊处理）
		}
	}
	err = channel.Update()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	service.ResetProxyClientCache()
	channel.Key = ""
	clearChannelInfo(&channel.Channel)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    channel,
	})
	return
}

func UpdateChannelPriorities(c *gin.Context) {
	if model.IsChannelRoutingV2StrictWrites() {
		common.ApiErrorMsg(c, "新路由模式下 priority 已迁移到 route scope，请使用 /api/channel-route-scopes")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxUpdateChannelBodyBytes)
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "请求体过大",
			})
			return
		}
		common.ApiError(c, err)
		return
	}

	var updates []ChannelPriorityUpdate
	if err := common.Unmarshal(body, &updates); err != nil || len(updates) == 0 {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "参数错误",
		})
		return
	}
	seenIDs := make(map[int]struct{}, len(updates))
	for _, update := range updates {
		if update.Id <= 0 || update.Priority == nil || *update.Priority < 0 {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "参数错误",
			})
			return
		}
		if _, exists := seenIDs[update.Id]; exists {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "参数错误",
			})
			return
		}
		seenIDs[update.Id] = struct{}{}
	}

	changed := false
	err = model.DB.Transaction(func(tx *gorm.DB) error {
		for _, update := range updates {
			var channel model.Channel
			if err := tx.Select("id", "priority").Where("id = ?", update.Id).First(&channel).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return fmt.Errorf("渠道不存在: %d", update.Id)
				}
				return err
			}
			if channel.GetPriority() == *update.Priority {
				continue
			}
			changed = true
			result := tx.Model(&model.Channel{}).
				Where("id = ?", update.Id).
				Select("priority").
				Update("priority", *update.Priority)
			if result.Error != nil {
				return result.Error
			}
			if err := tx.Model(&model.Ability{}).
				Where("channel_id = ?", update.Id).
				Select("priority").
				Update("priority", *update.Priority).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		common.ApiError(c, err)
		return
	}

	if changed {
		model.InitChannelCache()
		service.ResetProxyClientCache()
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    len(updates),
	})
}

func UpdateChannelPinOrders(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxUpdateChannelBodyBytes)
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "请求体过大",
			})
			return
		}
		common.ApiError(c, err)
		return
	}

	var updates []model.ChannelPinOrder
	if err := common.Unmarshal(body, &updates); err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "参数错误",
		})
		return
	}
	if err := model.UpdateChannelPinOrders(updates); err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    len(updates),
	})
}

// preserveResponsesCapabilityRegistryOnUpdate keeps auto-observed capability
// evidence when an update payload omits the registry entirely. Payloads that
// carry an explicit registry (the web forms echo the full settings JSON) always
// win, so an operator can still clear observations deliberately.
func preserveResponsesCapabilityRegistryOnUpdate(channel *model.Channel, originChannel *model.Channel) {
	if channel == nil || originChannel == nil {
		return
	}
	originSettings := originChannel.GetOtherSettings()
	if originSettings.ResponsesCapabilityRegistry == nil {
		return
	}
	nextSettings := channel.GetOtherSettings()
	if nextSettings.ResponsesCapabilityRegistry != nil {
		return
	}
	nextSettings.ResponsesCapabilityRegistry = originSettings.ResponsesCapabilityRegistry
	channel.SetOtherSettings(nextSettings)
}

func resetResponsesCompactAutoFallbackOnModeChange(channel *model.Channel, originChannel *model.Channel, fallbackMetadataExplicitlySet bool) {
	if channel == nil || originChannel == nil {
		return
	}
	if channel.Type != constant.ChannelTypeOpenAI {
		normalizeResponsesCompactSettings(channel)
		return
	}
	nextSettings := channel.GetOtherSettings()
	originSettings := originChannel.GetOtherSettings()
	nextMode := nextSettings.NormalizedResponsesCompactModeSetting()
	originMode := originSettings.NormalizedResponsesCompactModeSetting()
	preservedRetryInterval := false
	if nextSettings.ResponsesCompactAutoFallbackRetryIntervalHours == 0 && originSettings.ResponsesCompactAutoFallbackRetryIntervalHours != 0 {
		nextSettings.ResponsesCompactAutoFallbackRetryIntervalHours = originSettings.ResponsesCompactAutoFallbackRetryIntervalHoursOrDefault()
		preservedRetryInterval = true
	}
	if nextMode != originMode {
		nextSettings.ResponsesCompactAutoFallbackDate = 0
		nextSettings.ResponsesCompactAutoFallbackAt = 0
		nextSettings.ResponsesCompactAutoFallbackReason = ""
		channel.SetOtherSettings(nextSettings)
		return
	}
	if !fallbackMetadataExplicitlySet && !hasResponsesCompactAutoFallbackState(&nextSettings) && hasResponsesCompactAutoFallbackState(&originSettings) {
		nextSettings.ResponsesCompactAutoFallbackDate = originSettings.ResponsesCompactAutoFallbackDate
		nextSettings.ResponsesCompactAutoFallbackAt = originSettings.ResponsesCompactAutoFallbackAt
		nextSettings.ResponsesCompactAutoFallbackReason = originSettings.ResponsesCompactAutoFallbackReason
		channel.SetOtherSettings(nextSettings)
	}
	if preservedRetryInterval {
		channel.SetOtherSettings(nextSettings)
	}
}

func hasResponsesCompactAutoFallbackState(settings *dto.ChannelOtherSettings) bool {
	return settings != nil &&
		(settings.ResponsesCompactAutoFallbackDate != 0 ||
			settings.ResponsesCompactAutoFallbackAt != 0 ||
			settings.ResponsesCompactAutoFallbackReason != "")
}

func responsesCompactAutoFallbackMetadataExplicitlySet(rawSettings string) bool {
	if strings.TrimSpace(rawSettings) == "" {
		return false
	}
	settings := map[string]any{}
	if err := common.UnmarshalJsonStr(rawSettings, &settings); err != nil {
		return false
	}
	_, hasDate := settings["responses_compact_auto_fallback_date"]
	_, hasAt := settings["responses_compact_auto_fallback_at"]
	_, hasReason := settings["responses_compact_auto_fallback_reason"]
	return hasDate || hasAt || hasReason
}

func normalizeResponsesCompactSettings(channel *model.Channel) {
	settings := channel.GetOtherSettings()
	if normalizeResponsesCompactSettingsForChannel(channel.Type, &settings) {
		channel.SetOtherSettings(settings)
	}
}

func normalizeResponsesCompactSettingsForChannel(channelType int, settings *dto.ChannelOtherSettings) bool {
	if settings == nil {
		return false
	}
	if channelType == constant.ChannelTypeOpenAI {
		if settings.ResponsesCompactMode != "" {
			return false
		}
		settings.ResponsesCompactMode = dto.ResponsesCompactModeAuto
		return true
	}
	changed := false
	if settings.ResponsesCompactMode != dto.ResponsesCompactModeAuto {
		settings.ResponsesCompactMode = dto.ResponsesCompactModeAuto
		changed = true
	}
	if !hasResponsesCompactAuxiliarySettings(settings) {
		return changed
	}
	settings.ResponsesCompactAutoFallbackDate = 0
	settings.ResponsesCompactAutoFallbackAt = 0
	settings.ResponsesCompactAutoFallbackReason = ""
	settings.ResponsesCompactAutoFallbackRetryIntervalHours = 0
	settings.ResponsesCompactContextFallback = nil
	settings.ResponsesCompactSummaryModelFallback = nil
	settings.ResponsesCompactSummaryFallbackModels = nil
	settings.ResponsesRemoteCompactionFirstDataTimeoutSeconds = 0
	settings.PreferForResponsesCompactionWhenNamespaceUnsupported = nil
	settings.ResponsesUpstreamProfile = ""
	return true
}

func hasResponsesCompactAuxiliarySettings(settings *dto.ChannelOtherSettings) bool {
	if settings == nil {
		return false
	}
	return settings.ResponsesCompactAutoFallbackDate != 0 ||
		settings.ResponsesCompactAutoFallbackAt != 0 ||
		settings.ResponsesCompactAutoFallbackReason != "" ||
		settings.ResponsesCompactAutoFallbackRetryIntervalHours != 0 ||
		settings.ResponsesCompactContextFallback != nil ||
		settings.ResponsesCompactSummaryModelFallback != nil ||
		len(settings.ResponsesCompactSummaryFallbackModels) > 0 ||
		settings.ResponsesRemoteCompactionFirstDataTimeoutSeconds != 0 ||
		settings.PreferForResponsesCompactionWhenNamespaceUnsupported != nil ||
		settings.ResponsesUpstreamProfile != ""
}

func FetchModels(c *gin.Context) {
	var req struct {
		BaseURL string `json:"base_url"`
		Type    int    `json:"type"`
		Key     string `json:"key"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "Invalid request",
		})
		return
	}

	baseURL := req.BaseURL
	if baseURL == "" {
		var ok bool
		baseURL, ok = constant.ChannelBaseURL(req.Type)
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{
				"success": false,
				"message": "Invalid channel type",
			})
			return
		}
	}

	// remove line breaks and extra spaces.
	key := strings.TrimSpace(req.Key)
	key = strings.Split(key, "\n")[0]

	// baseURL 来自请求体，是用户可控的 fetch URL，与本函数通用分支同一
	// 信任边界：显式标记 SSRF 校验，避免该分支成为内网探测器。
	fetchModelsCtx := common.WithSSRFValidation(c.Request.Context())

	if req.Type == constant.ChannelTypeOllama {
		models, err := ollama.FetchOllamaModels(fetchModelsCtx, baseURL, key)
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": fmt.Sprintf("获取Ollama模型失败: %s", err.Error()),
			})
			return
		}

		names := make([]string, 0, len(models))
		for _, modelInfo := range models {
			names = append(names, modelInfo.Name)
		}

		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"data":    names,
		})
		return
	}

	if req.Type == constant.ChannelTypeGemini {
		models, err := gemini.FetchGeminiModels(fetchModelsCtx, baseURL, key, "")
		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": fmt.Sprintf("获取Gemini模型失败: %s", err.Error()),
			})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"data":    models,
		})
		return
	}

	// baseURL 来自请求体，是用户可控的 fetch URL。必须走共享客户端并打上
	// common.WithSSRFValidation，让传输层按 SSRF 策略校验目的地；裸
	// &http.Client{} 会让这个接口变成可探测内网的代理，也不受 RelayTimeout 约束。
	client := service.GetHttpClient()
	url := fmt.Sprintf("%s/v1/models", baseURL)

	request, err := http.NewRequest("GET", url, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	request = request.WithContext(common.WithSSRFValidation(c.Request.Context()))

	request.Header.Set("Authorization", "Bearer "+key)

	response, err := client.Do(request)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	defer response.Body.Close()
	//check status code
	if response.StatusCode != http.StatusOK {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": "Failed to fetch models",
		})
		return
	}

	var result struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}

	// base_url 由调用方提供，上游可返回任意大小的响应体；直接解码会让每个
	// 并发请求各持一份完整响应。模型列表属于小 JSON 信封，用对应档位封顶，
	// 超限显式失败而不是截断后当成完整列表解析。
	responseBody, err := common.ReadAllWithLimit(response.Body, common.UpstreamSmallResponseLimit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	if err := common.Unmarshal(responseBody, &result); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	var models []string
	for _, model := range result.Data {
		models = append(models, model.ID)
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    models,
	})
}

func BatchSetChannelTag(c *gin.Context) {
	channelBatch := ChannelBatch{}
	err := c.ShouldBindJSON(&channelBatch)
	if err != nil || len(channelBatch.Ids) == 0 {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "参数错误",
		})
		return
	}
	if len(channelBatch.Ids) > maxChannelBatchIds {
		common.ApiErrorI18n(c, i18n.MsgBatchTooMany, map[string]any{"Max": maxChannelBatchIds})
		return
	}
	err = model.BatchSetChannelTag(channelBatch.Ids, channelBatch.Tag)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    len(channelBatch.Ids),
	})
	return
}

// GetTagGroups 返回带该标签的全部渠道共同拥有的分组（交集）。
// 按标签批量编辑会整列覆盖 group，前端表单必须回填当前值，否则操作员
// 只勾选新增分组时，其余分组会被静默删除。
func GetTagGroups(c *gin.Context) {
	tag := c.Query("tag")
	if tag == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "tag不能为空",
		})
		return
	}

	channels, err := model.GetChannelsByTag(tag, false, false)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	var shared []string
	for i, channel := range channels {
		groups := channel.GetGroups()
		if i == 0 {
			shared = groups
			continue
		}
		shared = intersectStringList(shared, groups)
		if len(shared) == 0 {
			break
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    shared,
	})
	return
}

func intersectStringList(a, b []string) []string {
	keep := make(map[string]struct{}, len(b))
	for _, v := range b {
		keep[v] = struct{}{}
	}
	result := make([]string, 0, len(a))
	for _, v := range a {
		if _, ok := keep[v]; ok {
			result = append(result, v)
			delete(keep, v)
		}
	}
	return result
}

func GetTagModels(c *gin.Context) {
	tag := c.Query("tag")
	if tag == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "tag不能为空",
		})
		return
	}

	channels, err := model.GetChannelsByTag(tag, false, false) // idSort=false, selectAll=false
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	var longestModels string
	maxLength := 0

	// Find the longest models string among all channels with the given tag
	for _, channel := range channels {
		if channel.Models != "" {
			currentModels := strings.Split(channel.Models, ",")
			if len(currentModels) > maxLength {
				maxLength = len(currentModels)
				longestModels = channel.Models
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    longestModels,
	})
	return
}

// CopyChannel handles cloning an existing channel with its key.
// POST /api/channel/copy/:id
// Optional query params:
//
//	suffix         - string appended to the original name (default "_复制")
//	reset_balance  - bool, when true will reset balance & used_quota to 0 (default true)
func CopyChannel(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "invalid id"})
		return
	}

	suffix := c.DefaultQuery("suffix", "_复制")
	resetBalance := true
	if rbStr := c.DefaultQuery("reset_balance", "true"); rbStr != "" {
		if v, err := strconv.ParseBool(rbStr); err == nil {
			resetBalance = v
		}
	}

	// fetch original channel with key
	origin, err := model.GetChannelById(id, true)
	if err != nil {
		common.SysError("failed to get channel by id: " + err.Error())
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "获取渠道信息失败，请稍后重试"})
		return
	}

	// clone channel
	clone := *origin // shallow copy is sufficient as we will overwrite primitives
	clone.Id = 0     // let DB auto-generate
	clone.CreatedTime = common.GetTimestamp()
	clone.Name = origin.Name + suffix
	clone.TestTime = 0
	clone.ResponseTime = 0
	// Pinning is management-only metadata; a cloned channel starts unpinned.
	clone.PinOrder = common.GetPointer[int64](0)
	if resetBalance {
		clone.Balance = 0
		clone.UsedQuota = 0
		clone.BalanceUpdatedTime = 0
	}

	// 复制出来的渠道必须与新建/更新走同一套渠道校验：脏行（历史遗留或手工
	// 改库）在新建/更新时被拒，复制却能把它原样复制出来，错误点离因过远。
	// 上游 upstream/main 的 CopyChannel 在插入前调用 clone.ValidateSettings()，
	// 且上游的 ValidateSettings 覆盖 Proxy/HTTP transport 与 other_settings；
	// 宿主把它们拆在控制器层的校验里，这里直接复用保存路径的
	// validateChannelContent（isAdd=false）：同一条判定、不写回归一化结果，
	// 被复制的行与源渠道逐字段一致。
	if err := validateChannelContent(&clone, false); err != nil {
		common.SysError("failed to validate cloned channel: " + err.Error())
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "复制渠道失败：渠道设置不合法"})
		return
	}

	// insert
	if err := model.InsertChannel(&clone); err != nil {
		common.SysError("failed to clone channel: " + err.Error())
		c.JSON(http.StatusOK, gin.H{"success": false, "message": "复制渠道失败，请稍后重试"})
		return
	}
	model.InitChannelCache()
	// success
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": gin.H{"id": clone.Id}})
}

// MultiKeyManageRequest represents the request for multi-key management operations
type MultiKeyManageRequest struct {
	ChannelId int    `json:"channel_id"`
	Action    string `json:"action"`              // "disable_key", "enable_key", "delete_key", "delete_disabled_keys", "get_key_status"
	KeyIndex  *int   `json:"key_index,omitempty"` // for disable_key, enable_key, and delete_key actions
	Page      int    `json:"page,omitempty"`      // for get_key_status pagination
	PageSize  int    `json:"page_size,omitempty"` // for get_key_status pagination
	Status    *int   `json:"status,omitempty"`    // for get_key_status filtering: 1=enabled, 2=manual_disabled, 3=auto_disabled, nil=all
}

// MultiKeyStatusResponse represents the response for key status query
type MultiKeyStatusResponse struct {
	Keys       []KeyStatus `json:"keys"`
	Total      int         `json:"total"`
	Page       int         `json:"page"`
	PageSize   int         `json:"page_size"`
	TotalPages int         `json:"total_pages"`
	// Statistics
	EnabledCount        int `json:"enabled_count"`
	ManualDisabledCount int `json:"manual_disabled_count"`
	AutoDisabledCount   int `json:"auto_disabled_count"`
}

type KeyStatus struct {
	Index        int    `json:"index"`
	Status       int    `json:"status"` // 1: enabled, 2: disabled
	DisabledTime int64  `json:"disabled_time,omitempty"`
	Reason       string `json:"reason,omitempty"`
	KeyPreview   string `json:"key_preview"` // first 10 chars of key for identification
}

// ManageMultiKeys handles multi-key management operations
func ManageMultiKeys(c *gin.Context) {
	request := MultiKeyManageRequest{}
	err := c.ShouldBindJSON(&request)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	channel, err := model.GetChannelById(request.ChannelId, true)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "渠道不存在",
		})
		return
	}

	if !channel.ChannelInfo.IsMultiKey {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "该渠道不是多密钥模式",
		})
		return
	}

	lock := model.GetChannelPollingLock(channel.Id)
	lock.Lock()
	defer lock.Unlock()

	switch request.Action {
	case "get_key_status":
		keys := channel.GetKeys()

		// Default pagination parameters
		page := request.Page
		pageSize := request.PageSize
		if page <= 0 {
			page = 1
		}
		if pageSize <= 0 {
			pageSize = 50 // Default page size
		}

		// Statistics for all keys (unchanged by filtering)
		var enabledCount, manualDisabledCount, autoDisabledCount int

		// Build all key status data first
		var allKeyStatusList []KeyStatus
		for i, key := range keys {
			status := 1 // default enabled
			var disabledTime int64
			var reason string

			if channel.ChannelInfo.MultiKeyStatusList != nil {
				if s, exists := channel.ChannelInfo.MultiKeyStatusList[i]; exists {
					status = s
				}
			}

			// Count for statistics (all keys)
			switch status {
			case 1:
				enabledCount++
			case 2:
				manualDisabledCount++
			case 3:
				autoDisabledCount++
			}

			if status != 1 {
				if channel.ChannelInfo.MultiKeyDisabledTime != nil {
					disabledTime = channel.ChannelInfo.MultiKeyDisabledTime[i]
				}
				if channel.ChannelInfo.MultiKeyDisabledReason != nil {
					reason = channel.ChannelInfo.MultiKeyDisabledReason[i]
				}
			}

			// Create key preview (first 10 chars)
			keyPreview := key
			if len(key) > 10 {
				keyPreview = key[:10] + "..."
			}

			allKeyStatusList = append(allKeyStatusList, KeyStatus{
				Index:        i,
				Status:       status,
				DisabledTime: disabledTime,
				Reason:       reason,
				KeyPreview:   keyPreview,
			})
		}

		// Apply status filter if specified
		var filteredKeyStatusList []KeyStatus
		if request.Status != nil {
			for _, keyStatus := range allKeyStatusList {
				if keyStatus.Status == *request.Status {
					filteredKeyStatusList = append(filteredKeyStatusList, keyStatus)
				}
			}
		} else {
			filteredKeyStatusList = allKeyStatusList
		}

		// Calculate pagination based on filtered results
		filteredTotal := len(filteredKeyStatusList)
		totalPages := (filteredTotal + pageSize - 1) / pageSize
		if totalPages == 0 {
			totalPages = 1
		}
		if page > totalPages {
			page = totalPages
		}

		// Calculate range for current page
		start := (page - 1) * pageSize
		end := start + pageSize
		if end > filteredTotal {
			end = filteredTotal
		}

		// Get the page data
		var pageKeyStatusList []KeyStatus
		if start < filteredTotal {
			pageKeyStatusList = filteredKeyStatusList[start:end]
		}

		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
			"data": MultiKeyStatusResponse{
				Keys:                pageKeyStatusList,
				Total:               filteredTotal, // Total of filtered results
				Page:                page,
				PageSize:            pageSize,
				TotalPages:          totalPages,
				EnabledCount:        enabledCount,        // Overall statistics
				ManualDisabledCount: manualDisabledCount, // Overall statistics
				AutoDisabledCount:   autoDisabledCount,   // Overall statistics
			},
		})
		return

	case "disable_key":
		if request.KeyIndex == nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "未指定要禁用的密钥索引",
			})
			return
		}

		keyIndex := *request.KeyIndex
		if keyIndex < 0 || keyIndex >= channel.ChannelInfo.MultiKeySize {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "密钥索引超出范围",
			})
			return
		}

		if channel.ChannelInfo.MultiKeyStatusList == nil {
			channel.ChannelInfo.MultiKeyStatusList = make(map[int]int)
		}
		if channel.ChannelInfo.MultiKeyDisabledTime == nil {
			channel.ChannelInfo.MultiKeyDisabledTime = make(map[int]int64)
		}
		if channel.ChannelInfo.MultiKeyDisabledReason == nil {
			channel.ChannelInfo.MultiKeyDisabledReason = make(map[int]string)
		}

		channel.ChannelInfo.MultiKeyStatusList[keyIndex] = 2 // disabled

		err = channel.Update()
		if err != nil {
			common.ApiError(c, err)
			return
		}

		model.InitChannelCache()
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "密钥已禁用",
		})
		return

	case "enable_key":
		if request.KeyIndex == nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "未指定要启用的密钥索引",
			})
			return
		}

		keyIndex := *request.KeyIndex
		if keyIndex < 0 || keyIndex >= channel.ChannelInfo.MultiKeySize {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "密钥索引超出范围",
			})
			return
		}

		// 从状态列表中删除该密钥的记录，使其回到默认启用状态
		if channel.ChannelInfo.MultiKeyStatusList != nil {
			delete(channel.ChannelInfo.MultiKeyStatusList, keyIndex)
		}
		if channel.ChannelInfo.MultiKeyDisabledTime != nil {
			delete(channel.ChannelInfo.MultiKeyDisabledTime, keyIndex)
		}
		if channel.ChannelInfo.MultiKeyDisabledReason != nil {
			delete(channel.ChannelInfo.MultiKeyDisabledReason, keyIndex)
		}

		err = channel.Update()
		if err != nil {
			common.ApiError(c, err)
			return
		}

		model.InitChannelCache()
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "密钥已启用",
		})
		return

	case "enable_all_keys":
		// 清空所有禁用状态，使所有密钥回到默认启用状态
		var enabledCount int
		if channel.ChannelInfo.MultiKeyStatusList != nil {
			enabledCount = len(channel.ChannelInfo.MultiKeyStatusList)
		}

		channel.ChannelInfo.MultiKeyStatusList = make(map[int]int)
		channel.ChannelInfo.MultiKeyDisabledTime = make(map[int]int64)
		channel.ChannelInfo.MultiKeyDisabledReason = make(map[int]string)

		err = channel.Update()
		if err != nil {
			common.ApiError(c, err)
			return
		}

		model.InitChannelCache()
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": fmt.Sprintf("已启用 %d 个密钥", enabledCount),
		})
		return

	case "disable_all_keys":
		// 禁用所有启用的密钥
		if channel.ChannelInfo.MultiKeyStatusList == nil {
			channel.ChannelInfo.MultiKeyStatusList = make(map[int]int)
		}
		if channel.ChannelInfo.MultiKeyDisabledTime == nil {
			channel.ChannelInfo.MultiKeyDisabledTime = make(map[int]int64)
		}
		if channel.ChannelInfo.MultiKeyDisabledReason == nil {
			channel.ChannelInfo.MultiKeyDisabledReason = make(map[int]string)
		}

		var disabledCount int
		for i := 0; i < channel.ChannelInfo.MultiKeySize; i++ {
			status := 1 // default enabled
			if s, exists := channel.ChannelInfo.MultiKeyStatusList[i]; exists {
				status = s
			}

			// 只禁用当前启用的密钥
			if status == 1 {
				channel.ChannelInfo.MultiKeyStatusList[i] = 2 // disabled
				disabledCount++
			}
		}

		if disabledCount == 0 {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "没有可禁用的密钥",
			})
			return
		}

		err = channel.Update()
		if err != nil {
			common.ApiError(c, err)
			return
		}

		model.InitChannelCache()
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": fmt.Sprintf("已禁用 %d 个密钥", disabledCount),
		})
		return

	case "delete_key":
		if request.KeyIndex == nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "未指定要删除的密钥索引",
			})
			return
		}

		keyIndex := *request.KeyIndex
		if keyIndex < 0 || keyIndex >= channel.ChannelInfo.MultiKeySize {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "密钥索引超出范围",
			})
			return
		}

		keys := channel.GetKeys()
		var remainingKeys []string
		var newStatusList = make(map[int]int)
		var newDisabledTime = make(map[int]int64)
		var newDisabledReason = make(map[int]string)

		newIndex := 0
		for i, key := range keys {
			// 跳过要删除的密钥
			if i == keyIndex {
				continue
			}

			remainingKeys = append(remainingKeys, key)

			// 保留其他密钥的状态信息，重新索引
			if channel.ChannelInfo.MultiKeyStatusList != nil {
				if status, exists := channel.ChannelInfo.MultiKeyStatusList[i]; exists && status != 1 {
					newStatusList[newIndex] = status
				}
			}
			if channel.ChannelInfo.MultiKeyDisabledTime != nil {
				if t, exists := channel.ChannelInfo.MultiKeyDisabledTime[i]; exists {
					newDisabledTime[newIndex] = t
				}
			}
			if channel.ChannelInfo.MultiKeyDisabledReason != nil {
				if r, exists := channel.ChannelInfo.MultiKeyDisabledReason[i]; exists {
					newDisabledReason[newIndex] = r
				}
			}
			newIndex++
		}

		if len(remainingKeys) == 0 {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "不能删除最后一个密钥",
			})
			return
		}

		// Update channel with remaining keys
		channel.Key = strings.Join(remainingKeys, "\n")
		channel.ChannelInfo.MultiKeySize = len(remainingKeys)
		channel.ChannelInfo.MultiKeyStatusList = newStatusList
		channel.ChannelInfo.MultiKeyDisabledTime = newDisabledTime
		channel.ChannelInfo.MultiKeyDisabledReason = newDisabledReason

		err = channel.Update()
		if err != nil {
			common.ApiError(c, err)
			return
		}

		model.InitChannelCache()
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "密钥已删除",
		})
		return

	case "delete_disabled_keys":
		keys := channel.GetKeys()
		var remainingKeys []string
		var deletedCount int
		var newStatusList = make(map[int]int)
		var newDisabledTime = make(map[int]int64)
		var newDisabledReason = make(map[int]string)

		newIndex := 0
		for i, key := range keys {
			status := 1 // default enabled
			if channel.ChannelInfo.MultiKeyStatusList != nil {
				if s, exists := channel.ChannelInfo.MultiKeyStatusList[i]; exists {
					status = s
				}
			}

			// 只删除自动禁用（status == 3）的密钥，保留启用（status == 1）和手动禁用（status == 2）的密钥
			if status == 3 {
				deletedCount++
			} else {
				remainingKeys = append(remainingKeys, key)
				// 保留非自动禁用密钥的状态信息，重新索引
				if status != 1 {
					newStatusList[newIndex] = status
					if channel.ChannelInfo.MultiKeyDisabledTime != nil {
						if t, exists := channel.ChannelInfo.MultiKeyDisabledTime[i]; exists {
							newDisabledTime[newIndex] = t
						}
					}
					if channel.ChannelInfo.MultiKeyDisabledReason != nil {
						if r, exists := channel.ChannelInfo.MultiKeyDisabledReason[i]; exists {
							newDisabledReason[newIndex] = r
						}
					}
				}
				newIndex++
			}
		}

		if deletedCount == 0 {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": "没有需要删除的自动禁用密钥",
			})
			return
		}

		// Update channel with remaining keys
		channel.Key = strings.Join(remainingKeys, "\n")
		channel.ChannelInfo.MultiKeySize = len(remainingKeys)
		channel.ChannelInfo.MultiKeyStatusList = newStatusList
		channel.ChannelInfo.MultiKeyDisabledTime = newDisabledTime
		channel.ChannelInfo.MultiKeyDisabledReason = newDisabledReason

		err = channel.Update()
		if err != nil {
			common.ApiError(c, err)
			return
		}

		model.InitChannelCache()
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": fmt.Sprintf("已删除 %d 个自动禁用的密钥", deletedCount),
			"data":    deletedCount,
		})
		return

	default:
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "不支持的操作",
		})
		return
	}
}

// OllamaPullModel 拉取 Ollama 模型
func OllamaPullModel(c *gin.Context) {
	var req struct {
		ChannelID int    `json:"channel_id"`
		ModelName string `json:"model_name"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "Invalid request parameters",
		})
		return
	}

	if req.ChannelID == 0 || req.ModelName == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "Channel ID and model name are required",
		})
		return
	}

	// 获取渠道信息
	channel, err := model.GetChannelById(req.ChannelID, true)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": "Channel not found",
		})
		return
	}

	// 检查是否是 Ollama 渠道
	if channel.Type != constant.ChannelTypeOllama {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "This operation is only supported for Ollama channels",
		})
		return
	}

	baseURL, ok := constant.ChannelBaseURL(channel.Type)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid channel type"})
		return
	}
	if channel.GetBaseURL() != "" {
		baseURL = channel.GetBaseURL()
	}

	key := strings.Split(channel.Key, "\n")[0]
	headers, ok := buildOllamaRuntimeHeaders(c, channel, key)
	if !ok {
		return
	}
	err = ollama.PullOllamaModel(baseURL, key, req.ModelName, headers)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": fmt.Sprintf("Failed to pull model: %s", err.Error()),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": fmt.Sprintf("Model %s pulled successfully", req.ModelName),
	})
}

// OllamaPullModelStream 流式拉取 Ollama 模型
func OllamaPullModelStream(c *gin.Context) {
	var req struct {
		ChannelID int    `json:"channel_id"`
		ModelName string `json:"model_name"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "Invalid request parameters",
		})
		return
	}

	if req.ChannelID == 0 || req.ModelName == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "Channel ID and model name are required",
		})
		return
	}

	// 获取渠道信息
	channel, err := model.GetChannelById(req.ChannelID, true)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": "Channel not found",
		})
		return
	}

	// 检查是否是 Ollama 渠道
	if channel.Type != constant.ChannelTypeOllama {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "This operation is only supported for Ollama channels",
		})
		return
	}

	baseURL, ok := constant.ChannelBaseURL(channel.Type)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid channel type"})
		return
	}
	if channel.GetBaseURL() != "" {
		baseURL = channel.GetBaseURL()
	}

	key := strings.Split(channel.Key, "\n")[0]
	headers, ok := buildOllamaRuntimeHeaders(c, channel, key)
	if !ok {
		return
	}

	// 设置 SSE 头部。X-Accel-Buffering 必须显式关闭，否则反代（nginx）会
	// 缓冲进度流，前端看不到实时进度；主 relay 路径由
	// relay/helper/common.go 的 SetEventStreamHeaders 统一设置，此处的
	// 手写头需与其对齐。
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Header("Access-Control-Allow-Origin", "*")

	// 创建进度回调函数
	progressCallback := func(progress ollama.OllamaPullResponse) {
		data, _ := common.Marshal(progress)
		fmt.Fprintf(c.Writer, "data: %s\n\n", string(data))
		c.Writer.Flush()
	}

	// 执行拉取
	err = ollama.PullOllamaModelStream(baseURL, key, req.ModelName, progressCallback, headers)

	if err != nil {
		errorData, _ := common.Marshal(gin.H{
			"error": err.Error(),
		})
		fmt.Fprintf(c.Writer, "data: %s\n\n", string(errorData))
	} else {
		successData, _ := common.Marshal(gin.H{
			"message": fmt.Sprintf("Model %s pulled successfully", req.ModelName),
		})
		fmt.Fprintf(c.Writer, "data: %s\n\n", string(successData))
	}

	// 发送结束标志
	fmt.Fprintf(c.Writer, "data: [DONE]\n\n")
	c.Writer.Flush()
}

// OllamaDeleteModel 删除 Ollama 模型
func OllamaDeleteModel(c *gin.Context) {
	var req struct {
		ChannelID int    `json:"channel_id"`
		ModelName string `json:"model_name"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "Invalid request parameters",
		})
		return
	}

	if req.ChannelID == 0 || req.ModelName == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "Channel ID and model name are required",
		})
		return
	}

	// 获取渠道信息
	channel, err := model.GetChannelById(req.ChannelID, true)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": "Channel not found",
		})
		return
	}

	// 检查是否是 Ollama 渠道
	if channel.Type != constant.ChannelTypeOllama {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "This operation is only supported for Ollama channels",
		})
		return
	}

	baseURL, ok := constant.ChannelBaseURL(channel.Type)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid channel type"})
		return
	}
	if channel.GetBaseURL() != "" {
		baseURL = channel.GetBaseURL()
	}

	key := strings.Split(channel.Key, "\n")[0]
	headers, ok := buildOllamaRuntimeHeaders(c, channel, key)
	if !ok {
		return
	}
	err = ollama.DeleteOllamaModel(baseURL, key, req.ModelName, headers)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": fmt.Sprintf("Failed to delete model: %s", err.Error()),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": fmt.Sprintf("Model %s deleted successfully", req.ModelName),
	})
}

// OllamaVersion 获取 Ollama 服务版本信息
func OllamaVersion(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "Invalid channel id",
		})
		return
	}

	channel, err := model.GetChannelById(id, true)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": "Channel not found",
		})
		return
	}

	if channel.Type != constant.ChannelTypeOllama {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "This operation is only supported for Ollama channels",
		})
		return
	}

	baseURL, ok := constant.ChannelBaseURL(channel.Type)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid channel type"})
		return
	}
	if channel.GetBaseURL() != "" {
		baseURL = channel.GetBaseURL()
	}

	key := strings.Split(channel.Key, "\n")[0]
	headers, ok := buildOllamaRuntimeHeaders(c, channel, key)
	if !ok {
		return
	}
	version, err := ollama.FetchOllamaVersion(baseURL, key, headers)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": fmt.Sprintf("获取Ollama版本失败: %s", err.Error()),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"version": version,
		},
	})
}
