package controller

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type copyChannelAPIResponse struct {
	Success bool `json:"success"`
	Data    struct {
		Id int `json:"id"`
	} `json:"data"`
	Message string `json:"message"`
}

func decodeCopyChannelAPIResponse(t *testing.T, recorderBody []byte) copyChannelAPIResponse {
	t.Helper()

	var response copyChannelAPIResponse
	require.NoError(t, common.Unmarshal(recorderBody, &response))
	return response
}

func countCSVParts(value string) int64 {
	count := int64(0)
	for _, item := range strings.Split(value, ",") {
		if strings.TrimSpace(item) != "" {
			count++
		}
	}
	return count
}

func TestCopyChannelPreservesRuntimeConfiguration(t *testing.T) {
	setupChannelControllerTestDB(t)

	baseURL := "https://upstream.example"
	modelMapping := `{"gpt-5.5-compact":"gpt-5.4"}`
	statusCodeMapping := `{"524":"502"}`
	setting := `{"proxy":"http://127.0.0.1:7890","system_prompt":"keep"}`
	// 选了 Codex Profile 就必须在 param_override 里无条件透传至少一个
	// x-codex-* 请求头（validateHeaderProfilePassthrough 的 Codex 门禁），
	// 否则这份配置在新建/更新路径上本就会被拒，复制路径也必须拒。
	paramOverride := `{"operations":[{"mode":"pass_headers","value":["User-Agent","Originator","x-codex-session-id"]}]}`
	headerOverride := `{"User-Agent":"` + dto.BuiltinCodexCLIUserAgent + `","Originator":"` + dto.BuiltinCodexCLIOriginator + `"}`
	remark := "copy all config"
	tag := "copy-test-tag"
	org := "org-test"
	testModel := "gpt-5.5"
	priority := int64(12)
	pinOrder := int64(1000)
	weight := uint(3)
	autoBan := 0
	settings := marshalChannelOtherSettingsForTest(t, dto.ChannelOtherSettings{
		HeaderPolicyMode: dto.HeaderPolicyModeMerge,
		UserAgentStrategy: &dto.UserAgentStrategy{
			Enabled:    true,
			Mode:       "round_robin",
			UserAgents: []string{dto.BuiltinCodexCLIUserAgent, "CustomAgent/1.0"},
		},
		HeaderProfileStrategy: &dto.HeaderProfileStrategy{
			Enabled:            true,
			Mode:               dto.HeaderProfileModeFixed,
			SelectedProfileIDs: []string{"codex-cli"},
			Profiles: []dto.HeaderProfile{
				{
					ID:       "codex-cli",
					Name:     "Codex CLI",
					Category: dto.HeaderProfileCategoryAICodingCLI,
					Headers: map[string]string{
						"User-Agent": dto.BuiltinCodexCLIUserAgent,
						"Originator": dto.BuiltinCodexCLIOriginator,
					},
				},
			},
		},
		AuxiliaryRequestHeaderPolicyEnabled: common.GetPointer(true),
		UpstreamModelUpdateCheckEnabled:     true,
	})

	origin := &model.Channel{
		Type:               constant.ChannelTypeOpenAI,
		Key:                "sk-copy-source",
		OpenAIOrganization: &org,
		TestModel:          &testModel,
		Status:             common.ChannelStatusEnabled,
		Name:               "copy-source",
		Weight:             &weight,
		CreatedTime:        123,
		TestTime:           456,
		ResponseTime:       789,
		BaseURL:            &baseURL,
		Other:              "origin-other",
		Balance:            12.34,
		BalanceUpdatedTime: 987,
		Models:             "gpt-5.5,gpt-5.5-compact",
		Group:              "default,codex",
		UsedQuota:          5678,
		ModelMapping:       &modelMapping,
		StatusCodeMapping:  &statusCodeMapping,
		Priority:           &priority,
		PinOrder:           &pinOrder,
		AutoBan:            &autoBan,
		OtherInfo:          `{"upstream":"mynav"}`,
		Tag:                &tag,
		Setting:            &setting,
		ParamOverride:      &paramOverride,
		HeaderOverride:     &headerOverride,
		Remark:             &remark,
		ChannelInfo: model.ChannelInfo{
			IsMultiKey:           true,
			MultiKeySize:         2,
			MultiKeyStatusList:   map[int]int{0: common.ChannelStatusEnabled, 1: common.ChannelStatusManuallyDisabled},
			MultiKeyPollingIndex: 1,
			MultiKeyMode:         constant.MultiKeyModePolling,
		},
		OtherSettings: settings,
	}
	require.NoError(t, model.DB.Create(origin).Error)

	ctx, recorder := newChannelControllerContext(t, http.MethodPost, "/api/channel/copy/"+strconv.Itoa(origin.Id), map[string]any{})
	ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(origin.Id)}}

	beforeCopy := common.GetTimestamp()
	CopyChannel(ctx)
	afterCopy := common.GetTimestamp()

	response := decodeCopyChannelAPIResponse(t, recorder.Body.Bytes())
	require.True(t, response.Success, response.Message)
	require.NotZero(t, response.Data.Id)
	require.NotEqual(t, origin.Id, response.Data.Id)

	clone, err := model.GetChannelById(response.Data.Id, true)
	require.NoError(t, err)
	require.Equal(t, origin.Name+"_复制", clone.Name)
	require.NotEqual(t, origin.CreatedTime, clone.CreatedTime)
	require.GreaterOrEqual(t, clone.CreatedTime, beforeCopy)
	require.LessOrEqual(t, clone.CreatedTime, afterCopy)
	require.Equal(t, int64(0), clone.TestTime)
	require.Equal(t, 0, clone.ResponseTime)
	require.Zero(t, clone.Balance)
	require.Zero(t, clone.UsedQuota)
	require.Zero(t, clone.BalanceUpdatedTime)

	require.Equal(t, origin.Type, clone.Type)
	require.Equal(t, origin.Key, clone.Key)
	require.Equal(t, origin.OpenAIOrganization, clone.OpenAIOrganization)
	require.Equal(t, origin.TestModel, clone.TestModel)
	require.Equal(t, origin.Status, clone.Status)
	require.Equal(t, origin.Weight, clone.Weight)
	require.Equal(t, origin.BaseURL, clone.BaseURL)
	require.Equal(t, origin.Other, clone.Other)
	require.Equal(t, origin.Models, clone.Models)
	require.Equal(t, origin.Group, clone.Group)
	require.Equal(t, origin.ModelMapping, clone.ModelMapping)
	require.Equal(t, origin.StatusCodeMapping, clone.StatusCodeMapping)
	require.Equal(t, origin.Priority, clone.Priority)
	require.Equal(t, int64(0), clone.GetPinOrder())
	require.Equal(t, origin.AutoBan, clone.AutoBan)
	require.Equal(t, origin.OtherInfo, clone.OtherInfo)
	require.Equal(t, origin.Tag, clone.Tag)
	require.Equal(t, origin.Setting, clone.Setting)
	require.Equal(t, origin.ParamOverride, clone.ParamOverride)
	require.Equal(t, origin.HeaderOverride, clone.HeaderOverride)
	require.Equal(t, origin.Remark, clone.Remark)
	require.Equal(t, origin.ChannelInfo, clone.ChannelInfo)
	require.Equal(t, origin.OtherSettings, clone.OtherSettings)

	clonedSettings := clone.GetOtherSettings()
	require.Equal(t, dto.HeaderPolicyModeMerge, clonedSettings.HeaderPolicyMode)
	require.NotNil(t, clonedSettings.HeaderProfileStrategy)
	require.Equal(t, []string{"codex-cli"}, clonedSettings.HeaderProfileStrategy.SelectedProfileIDs)
	require.NotNil(t, clonedSettings.UserAgentStrategy)
	require.Equal(t, []string{dto.BuiltinCodexCLIUserAgent, "CustomAgent/1.0"}, clonedSettings.UserAgentStrategy.UserAgents)

	var abilityCount int64
	require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id = ?", clone.Id).Count(&abilityCount).Error)
	expectedAbilities := countCSVParts(origin.Models) * countCSVParts(origin.Group)
	require.Equal(t, expectedAbilities, abilityCount)
}

func TestCopyChannelMissingSourceReturnsError(t *testing.T) {
	setupChannelControllerTestDB(t)

	ctx, recorder := newChannelControllerContext(t, http.MethodPost, "/api/channel/copy/404", map[string]any{})
	ctx.Params = gin.Params{{Key: "id", Value: "404"}}

	CopyChannel(ctx)

	response := decodeCopyChannelAPIResponse(t, recorder.Body.Bytes())
	require.False(t, response.Success)
	require.NotEmpty(t, response.Message)
}

func TestCopyChannelAllowsEmptyOtherSettings(t *testing.T) {
	setupChannelControllerTestDB(t)

	origin := &model.Channel{
		Type:   constant.ChannelTypeOpenAI,
		Key:    "sk-copy-source",
		Status: common.ChannelStatusEnabled,
		Name:   "copy-empty-settings",
		Models: "gpt-5.5",
		Group:  "default",
	}
	require.NoError(t, model.DB.Create(origin).Error)

	ctx, recorder := newChannelControllerContext(t, http.MethodPost, "/api/channel/copy/"+strconv.Itoa(origin.Id), map[string]any{})
	ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(origin.Id)}}

	CopyChannel(ctx)

	response := decodeCopyChannelAPIResponse(t, recorder.Body.Bytes())
	require.True(t, response.Success, response.Message)

	clone, err := model.GetChannelById(response.Data.Id, true)
	require.NoError(t, err)
	require.Empty(t, clone.OtherSettings)
	require.Equal(t, dto.ChannelOtherSettings{}, clone.GetOtherSettings())
}

// 复制渠道必须与新建/更新走同一套渠道设置校验：脏行（历史遗留或手工改库）
// 在新建/更新时被拒，复制却能把它原样复制出来，错误点离因过远。
// 上游 upstream/main 的 CopyChannel 同样在插入前调用 clone.ValidateSettings()。
func TestCopyChannelRejectsInvalidTransportSettings(t *testing.T) {
	setupChannelControllerTestDB(t)

	invalidSetting := `{"http_protocol":"http3"}`
	origin := &model.Channel{
		Type:    constant.ChannelTypeOpenAI,
		Key:     "sk-copy-source",
		Status:  common.ChannelStatusEnabled,
		Name:    "copy-invalid-transport",
		Models:  "gpt-5.5",
		Group:   "default",
		Setting: &invalidSetting,
	}
	require.NoError(t, model.DB.Create(origin).Error)

	ctx, recorder := newChannelControllerContext(t, http.MethodPost, "/api/channel/copy/"+strconv.Itoa(origin.Id), map[string]any{})
	ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(origin.Id)}}

	CopyChannel(ctx)

	response := decodeCopyChannelAPIResponse(t, recorder.Body.Bytes())
	require.False(t, response.Success, "复制渠道必须拒绝非法渠道设置")

	var count int64
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("name = ?", origin.Name+"_复制").Count(&count).Error)
	require.Zero(t, count, "校验失败时不得写入复制出来的渠道")
}

func TestCopyChannelAcceptsValidTransportSettings(t *testing.T) {
	setupChannelControllerTestDB(t)

	validSetting := `{"http_protocol":"http1","http2_connection_shards":1}`
	origin := &model.Channel{
		Type:    constant.ChannelTypeOpenAI,
		Key:     "sk-copy-source",
		Status:  common.ChannelStatusEnabled,
		Name:    "copy-valid-transport",
		Models:  "gpt-5.5",
		Group:   "default",
		Setting: &validSetting,
	}
	require.NoError(t, model.DB.Create(origin).Error)

	ctx, recorder := newChannelControllerContext(t, http.MethodPost, "/api/channel/copy/"+strconv.Itoa(origin.Id), map[string]any{})
	ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(origin.Id)}}

	CopyChannel(ctx)

	response := decodeCopyChannelAPIResponse(t, recorder.Body.Bytes())
	require.True(t, response.Success, response.Message)

	var count int64
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("name = ?", origin.Name+"_复制").Count(&count).Error)
	require.Equal(t, int64(1), count)
}

// 复制渠道必须与新建/更新走同一套渠道设置校验：新建/更新除 channel setting 外
// 还校验 other_settings（tool_loss_policy、header profile 策略）与 param_override，
// 复制路径漏掉这些时，脏行会被原样复制一份出来。
func TestCopyChannelRejectsInvalidOtherSettings(t *testing.T) {
	setupChannelControllerTestDB(t)

	origin := &model.Channel{
		Type:          constant.ChannelTypeOpenAI,
		Key:           "sk-copy-source",
		Status:        common.ChannelStatusEnabled,
		Name:          "copy-invalid-tool-loss-policy",
		Models:        "gpt-5.5",
		Group:         "default",
		OtherSettings: `{"tool_loss_policy":"bogus"}`,
	}
	require.NoError(t, model.DB.Create(origin).Error)

	ctx, recorder := newChannelControllerContext(t, http.MethodPost, "/api/channel/copy/"+strconv.Itoa(origin.Id), map[string]any{})
	ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(origin.Id)}}

	CopyChannel(ctx)

	response := decodeCopyChannelAPIResponse(t, recorder.Body.Bytes())
	require.False(t, response.Success, "复制渠道必须拒绝非法的其他设置")

	var count int64
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("name = ?", origin.Name+"_复制").Count(&count).Error)
	require.Zero(t, count, "校验失败时不得写入复制出来的渠道")
}

func TestCopyChannelRejectsMalformedOtherSettings(t *testing.T) {
	setupChannelControllerTestDB(t)

	origin := &model.Channel{
		Type:          constant.ChannelTypeOpenAI,
		Key:           "sk-copy-source",
		Status:        common.ChannelStatusEnabled,
		Name:          "copy-malformed-other-settings",
		Models:        "gpt-5.5",
		Group:         "default",
		OtherSettings: `{"tool_loss_policy":`,
	}
	require.NoError(t, model.DB.Create(origin).Error)

	ctx, recorder := newChannelControllerContext(t, http.MethodPost, "/api/channel/copy/"+strconv.Itoa(origin.Id), map[string]any{})
	ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(origin.Id)}}

	CopyChannel(ctx)

	response := decodeCopyChannelAPIResponse(t, recorder.Body.Bytes())
	require.False(t, response.Success, "复制渠道必须拒绝无法解析的其他设置")

	var count int64
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("name = ?", origin.Name+"_复制").Count(&count).Error)
	require.Zero(t, count, "校验失败时不得写入复制出来的渠道")
}

func TestCopyChannelRejectsMalformedParamOverride(t *testing.T) {
	setupChannelControllerTestDB(t)

	paramOverride := `{"operations":[`
	origin := &model.Channel{
		Type:          constant.ChannelTypeOpenAI,
		Key:           "sk-copy-source",
		Status:        common.ChannelStatusEnabled,
		Name:          "copy-malformed-param-override",
		Models:        "gpt-5.5",
		Group:         "default",
		ParamOverride: &paramOverride,
	}
	require.NoError(t, model.DB.Create(origin).Error)

	ctx, recorder := newChannelControllerContext(t, http.MethodPost, "/api/channel/copy/"+strconv.Itoa(origin.Id), map[string]any{})
	ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(origin.Id)}}

	CopyChannel(ctx)

	response := decodeCopyChannelAPIResponse(t, recorder.Body.Bytes())
	require.False(t, response.Success, "复制渠道必须拒绝无法解析的参数覆写")

	var count int64
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("name = ?", origin.Name+"_复制").Count(&count).Error)
	require.Zero(t, count, "校验失败时不得写入复制出来的渠道")
}

// 对照用例：合法的其他设置与参数覆写仍要能复制。
func TestCopyChannelAcceptsValidOtherSettingsAndParamOverride(t *testing.T) {
	setupChannelControllerTestDB(t)

	paramOverride := `{"operations":[{"mode":"pass_headers","value":["User-Agent"]}]}`
	origin := &model.Channel{
		Type:          constant.ChannelTypeOpenAI,
		Key:           "sk-copy-source",
		Status:        common.ChannelStatusEnabled,
		Name:          "copy-valid-other-settings",
		Models:        "gpt-5.5",
		Group:         "default",
		OtherSettings: `{"tool_loss_policy":"safe"}`,
		ParamOverride: &paramOverride,
	}
	require.NoError(t, model.DB.Create(origin).Error)

	ctx, recorder := newChannelControllerContext(t, http.MethodPost, "/api/channel/copy/"+strconv.Itoa(origin.Id), map[string]any{})
	ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(origin.Id)}}

	CopyChannel(ctx)

	response := decodeCopyChannelAPIResponse(t, recorder.Body.Bytes())
	require.True(t, response.Success, response.Message)

	clone, err := model.GetChannelById(response.Data.Id, true)
	require.NoError(t, err)
	require.Equal(t, "safe", clone.GetOtherSettings().ToolLossPolicy)
}

// 复制路径必须与新建/更新的保存期校验一致：保存路径会拒绝的每一类脏值，
// 复制路径也必须拒绝且不写入新行。每条用例先用 validateChannel（保存路径的
// 渠道校验）对同形状的渠道证明该值确实被保存路径拒绝，再走 CopyChannel。
// 「保存拒、复制放行」的半套校验此前已修过两轮，这里按值逐类钉死。
func TestCopyChannelRejectsRowsThatSavePathRejects(t *testing.T) {
	invalidMapping := `{"broken":`
	cases := []struct {
		name        string
		mutate      func(*model.Channel)
		wantSaveErr string
	}{
		{
			name:        "header_policy_mode 非法",
			mutate:      func(ch *model.Channel) { ch.OtherSettings = `{"header_policy_mode":"bogus"}` },
			wantSaveErr: "请求头优先级模式不合法",
		},
		{
			name:        "UA 策略启用但缺模式",
			mutate:      func(ch *model.Channel) { ch.OtherSettings = `{"ua_strategy":{"enabled":true}}` },
			wantSaveErr: "UA 策略启用后必须提供合法的模式",
		},
		{
			name:        "request_body_limit.max_bytes 为负",
			mutate:      func(ch *model.Channel) { ch.OtherSettings = `{"request_body_limit":{"max_bytes":-1}}` },
			wantSaveErr: "request_body_limit.max_bytes 不能小于 0",
		},
		{
			name: "responses compact 自动回退重试间隔越界",
			mutate: func(ch *model.Channel) {
				ch.OtherSettings = `{"responses_compact_auto_fallback_retry_interval_hours":999}`
			},
			wantSaveErr: "responses compact 自动回退重试间隔必须在 1 到 168 小时之间",
		},
		{
			name: "remote compaction 首个 data 事件超时越界",
			mutate: func(ch *model.Channel) {
				ch.OtherSettings = `{"responses_remote_compaction_first_data_timeout_seconds":999}`
			},
			wantSaveErr: "remote compaction 首个 data 事件超时必须在 1 到 300 秒之间",
		},
		{
			name:        "max_concurrency 为负",
			mutate:      func(ch *model.Channel) { ch.MaxConcurrency = -1 },
			wantSaveErr: "max_concurrency 不能为负数",
		},
		{
			name:        "model_mapping 非法",
			mutate:      func(ch *model.Channel) { ch.ModelMapping = &invalidMapping },
			wantSaveErr: "model_mapping 格式错误",
		},
		{
			name: "VertexAI 部署地区缺失",
			mutate: func(ch *model.Channel) {
				ch.Type = constant.ChannelTypeVertexAi
				ch.Other = ""
			},
			wantSaveErr: "部署地区不能为空",
		},
		{
			name: "Codex key 不是 JSON 对象",
			mutate: func(ch *model.Channel) {
				ch.Type = constant.ChannelTypeCodex
				ch.Key = "sk-plain-text"
			},
			wantSaveErr: "Codex key must be a valid JSON object",
		},
		{
			name: "header_override 模板不是合法的字符串表",
			mutate: func(ch *model.Channel) {
				bad := `{"X-A"::}`
				ch.HeaderOverride = &bad
			},
			wantSaveErr: "header_override 格式错误",
		},
		{
			name: "渠道类型未登记",
			mutate: func(ch *model.Channel) {
				ch.Type = 999
			},
			wantSaveErr: "channel type is invalid: 999",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupChannelControllerTestDB(t)
			newOrigin := func() *model.Channel {
				ch := &model.Channel{
					Type:   constant.ChannelTypeOpenAI,
					Key:    "sk-copy-source",
					Status: common.ChannelStatusEnabled,
					Name:   "copy-dirty-row",
					Models: "gpt-5.5",
					Group:  "default",
				}
				tc.mutate(ch)
				return ch
			}
			require.ErrorContains(t, validateChannel(newOrigin(), false), tc.wantSaveErr)

			origin := newOrigin()
			require.NoError(t, model.DB.Create(origin).Error)

			ctx, recorder := newChannelControllerContext(t, http.MethodPost, "/api/channel/copy/"+strconv.Itoa(origin.Id), map[string]any{})
			ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(origin.Id)}}
			CopyChannel(ctx)

			response := decodeCopyChannelAPIResponse(t, recorder.Body.Bytes())
			require.False(t, response.Success, "复制渠道必须拒绝保存路径同样拒绝的脏行")

			var count int64
			require.NoError(t, model.DB.Model(&model.Channel{}).Where("name = ?", origin.Name+"_复制").Count(&count).Error)
			require.Zero(t, count, "校验失败时不得写入复制出来的渠道")
		})
	}
}

func TestCopyChannelPreservesDisabledStatusAndAbilities(t *testing.T) {
	setupChannelControllerTestDB(t)

	origin := &model.Channel{
		Type:   constant.ChannelTypeOpenAI,
		Key:    "sk-copy-source",
		Status: common.ChannelStatusManuallyDisabled,
		Name:   "copy-disabled-source",
		Models: "gpt-5.5",
		Group:  "default",
	}
	require.NoError(t, model.DB.Create(origin).Error)

	ctx, recorder := newChannelControllerContext(t, http.MethodPost, "/api/channel/copy/"+strconv.Itoa(origin.Id), map[string]any{})
	ctx.Params = gin.Params{{Key: "id", Value: strconv.Itoa(origin.Id)}}

	CopyChannel(ctx)

	response := decodeCopyChannelAPIResponse(t, recorder.Body.Bytes())
	require.True(t, response.Success, response.Message)

	clone, err := model.GetChannelById(response.Data.Id, true)
	require.NoError(t, err)
	require.Equal(t, common.ChannelStatusManuallyDisabled, clone.Status)

	var enabledCount int64
	require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id = ? AND enabled = ?", clone.Id, true).Count(&enabledCount).Error)
	require.Zero(t, enabledCount)
}
