package model

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRecordLogWithAdminInfoKeepsAuditForAdminsOnly(t *testing.T) {
	truncateTables(t)

	require.NoError(t, DB.Create(&User{
		Id:          101,
		Username:    "target-user",
		Password:    "password123",
		DisplayName: "target-user",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
	}).Error)

	RecordLogWithAdminInfo(101, LogTypeManage, "管理员增加用户额度 1000", map[string]interface{}{
		"admin_id":       7,
		"admin_username": "root-admin",
	})

	adminLogs, total, err := GetAllLogs(LogTypeManage, 0, 0, "", false, "", "", 0, 10, 0, "", "", "", false, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, adminLogs, 1)
	require.Contains(t, adminLogs[0].Other, "admin_info")
	require.Equal(t, "管理员增加用户额度 1000", adminLogs[0].Content)

	userLogs, total, err := GetUserLogs(101, LogTypeManage, 0, 0, "", false, "", 0, 10, "", "", "", false, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, userLogs, 1)
	require.NotContains(t, userLogs[0].Other, "admin_info")
	require.Equal(t, "管理员增加用户额度 1000", userLogs[0].Content)
}

func TestGetUserLogsRedactsResponsesRoutingDiagnostics(t *testing.T) {
	truncateTables(t)

	require.NoError(t, DB.Create(&User{
		Id:          103,
		Username:    "responses-routing-user",
		Password:    "password123",
		DisplayName: "responses-routing-user",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
	}).Error)

	routingOther := map[string]interface{}{
		"error_category":                                "upstream_4xx",
		"upstream_error_type":                           "invalid_request_error",
		"upstream_error_code":                           "unknown_parameter",
		"error_param":                                   "input[1].namespace",
		"error_event":                                   "response.failed",
		"request_path":                                  "/v1/responses",
		"upstream_request_path":                         "/v1/responses/compact",
		"responses_compact_mode":                        "native",
		"responses_compact_setting":                     "auto",
		"responses_compact_upstream_path":               "/v1/responses/compact",
		"responses_compact_final_upstream_path":         "/v1/responses",
		"responses_compact_native_channel_id":           901,
		"responses_compact_native_upstream_path":        "/v1/responses/compact",
		"responses_compact_native_status_code":          413,
		"responses_compact_auto_fallback_reason":        "upstream payload limit",
		"responses_compact_summary_model":               "gpt-5.6-sol",
		"responses_compact_summary_models":              []string{"gpt-5.6-sol", "gpt-5.6-terra"},
		"responses_routing_channel_skips":               []map[string]interface{}{{"channel_id": 902, "reason": "unsupported_custom_tools"}},
		"channel_capability_snapshot":                   map[string]interface{}{"profile": "provider-private"},
		"responses_reasoning_context_action":            "stripped_unsupported",
		"responses_codex_local_compaction_413_recovery": true,
	}
	require.NoError(t, LOG_DB.Create(&Log{
		UserId:    103,
		Username:  "responses-routing-user",
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeConsume,
		Content: "request completed, Responses Compact mode=native setting=auto " +
			"path=/v1/responses/compact native_path=/v1/responses/compact",
		ModelName: "gpt-5.6-sol",
		ChannelId: 901,
		TokenName: "token-a",
		Group:     "default",
		RequestId: "req-routing-audit",
		Other:     common.MapToJsonStr(routingOther),
	}).Error)

	adminLogs, total, err := GetAllLogs(LogTypeConsume, 0, 0, "", false, "", "", 0, 10, 0, "", "", "", false, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, adminLogs, 1)
	adminOther, err := common.StrToMap(adminLogs[0].Other)
	require.NoError(t, err)
	require.Equal(t, "native", adminOther["responses_compact_mode"])
	require.Contains(t, adminOther, "channel_capability_snapshot")
	require.Contains(t, adminOther, "responses_routing_channel_skips")
	require.Equal(t, 901, adminLogs[0].ChannelId)
	require.Contains(t, adminLogs[0].Content, "path=/v1/responses/compact")

	userLogs, total, err := GetUserLogs(103, LogTypeConsume, 0, 0, "", false, "", 0, 10, "", "", "", false, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, userLogs, 1)
	require.Zero(t, userLogs[0].ChannelId)
	require.Nil(t, userLogs[0].ChannelDetail)
	require.Equal(t, "request completed", userLogs[0].Content)

	userOther, err := common.StrToMap(userLogs[0].Other)
	require.NoError(t, err)
	require.Equal(t, "native", userOther["responses_compact_mode"])
	require.Equal(t, "/v1/responses", userOther["request_path"])
	userRoutingSummary, ok := userOther["responses_routing_summary"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, true, userRoutingSummary["automatic_reroute"])
	require.Equal(t, float64(1), userRoutingSummary["preflight_skip_count"])
	require.Equal(t, []interface{}{"unsupported_custom_tools"}, userRoutingSummary["reasons"])
	require.NotContains(t, common.MapToJsonStr(userRoutingSummary), "902")
	for _, key := range []string{
		"upstream_request_path",
		"responses_compact_setting",
		"responses_compact_upstream_path",
		"responses_compact_final_upstream_path",
		"responses_compact_native_channel_id",
		"responses_compact_native_upstream_path",
		"responses_compact_native_status_code",
		"responses_compact_auto_fallback_reason",
		"responses_compact_summary_model",
		"responses_compact_summary_models",
		"responses_routing_channel_skips",
		"channel_capability_snapshot",
		"responses_reasoning_context_action",
		"responses_codex_local_compaction_413_recovery",
		"error_category",
		"upstream_error_type",
		"upstream_error_code",
		"error_param",
		"error_event",
	} {
		require.NotContains(t, userOther, key)
	}
}

func TestRecordTopupLogStoresAdminOnlyAuditFields(t *testing.T) {
	truncateTables(t)

	previousNodeName := common.NodeName
	common.NodeName = "dev-node-a"
	t.Cleanup(func() {
		common.NodeName = previousNodeName
	})

	require.NoError(t, DB.Create(&User{
		Id:          102,
		Username:    "topup-user",
		Password:    "password123",
		DisplayName: "topup-user",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
	}).Error)

	RecordTopupLog(102, "使用在线充值成功", "198.51.100.23", "stripe", "stripe")

	var stored Log
	require.NoError(t, DB.Last(&stored).Error)
	require.Equal(t, LogTypeTopup, stored.Type)
	require.Equal(t, "198.51.100.23", stored.Ip)

	other, err := common.StrToMap(stored.Other)
	require.NoError(t, err)
	adminInfoRaw, ok := other["admin_info"]
	require.True(t, ok)

	adminInfo, ok := adminInfoRaw.(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "198.51.100.23", adminInfo["caller_ip"])
	require.Equal(t, "stripe", adminInfo["payment_method"])
	require.Equal(t, "stripe", adminInfo["callback_payment_method"])
	require.Equal(t, common.Version, adminInfo["version"])
	require.Equal(t, "dev-node-a", adminInfo["node_name"])
	require.Contains(t, adminInfo, "server_ip")

	userLogs, total, err := GetUserLogs(102, LogTypeTopup, 0, 0, "", false, "", 0, 10, "", "", "", false, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, userLogs, 1)
	require.NotContains(t, userLogs[0].Other, "admin_info")
}

func TestGetAllLogsAttachesNonSensitiveChannelDetail(t *testing.T) {
	truncateTables(t)

	baseURL := "https://upstream.example"
	tag := "mynav"
	testModel := "gpt-5.5"
	openAIOrganization := "org-hidden"
	priority := int64(12)
	weight := uint(30)
	autoBan := 1
	require.NoError(t, DB.Create(&Channel{
		Id:                 301,
		Type:               constant.ChannelTypeOpenAI,
		Status:             common.ChannelStatusEnabled,
		Name:               "mynav-primary",
		Key:                "sk-hidden",
		OpenAIOrganization: &openAIOrganization,
		BaseURL:            &baseURL,
		Models:             "gpt-5.5,gpt-5.5-compact",
		Group:              "default,codex",
		Tag:                &tag,
		TestModel:          &testModel,
		ResponseTime:       280,
		Priority:           &priority,
		Weight:             &weight,
		AutoBan:            &autoBan,
		ChannelInfo: ChannelInfo{
			IsMultiKey:   true,
			MultiKeySize: 3,
		},
	}).Error)
	require.NoError(t, LOG_DB.Create(&Log{
		UserId:    101,
		Username:  "target-user",
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeConsume,
		Content:   "consume",
		ModelName: "gpt-5.5",
		ChannelId: 301,
		TokenName: "token-a",
		Group:     "default",
		RequestId: "req-a",
		Other:     "{}",
	}).Error)

	adminLogs, total, err := GetAllLogs(LogTypeConsume, 0, 0, "", false, "", "", 0, 10, 0, "", "", "", false, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, adminLogs, 1)
	require.Equal(t, "mynav-primary", adminLogs[0].ChannelName)
	require.NotNil(t, adminLogs[0].ChannelDetail)
	require.Equal(t, 301, adminLogs[0].ChannelDetail.Id)
	require.Equal(t, "mynav-primary", adminLogs[0].ChannelDetail.Name)
	require.Equal(t, constant.ChannelTypeOpenAI, adminLogs[0].ChannelDetail.Type)
	require.Equal(t, "OpenAI", adminLogs[0].ChannelDetail.TypeName)
	require.Equal(t, common.ChannelStatusEnabled, adminLogs[0].ChannelDetail.Status)
	require.Equal(t, baseURL, adminLogs[0].ChannelDetail.BaseURL)
	require.Equal(t, "default,codex", adminLogs[0].ChannelDetail.Group)
	require.Equal(t, tag, adminLogs[0].ChannelDetail.Tag)
	require.Equal(t, testModel, adminLogs[0].ChannelDetail.TestModel)
	require.Equal(t, 280, adminLogs[0].ChannelDetail.ResponseTime)
	require.Equal(t, priority, *adminLogs[0].ChannelDetail.Priority)
	require.Equal(t, weight, *adminLogs[0].ChannelDetail.Weight)
	require.Equal(t, autoBan, *adminLogs[0].ChannelDetail.AutoBan)
	require.Equal(t, 2, adminLogs[0].ChannelDetail.ModelsCount)
	require.True(t, adminLogs[0].ChannelDetail.IsMultiKey)
	require.Equal(t, 3, adminLogs[0].ChannelDetail.MultiKeySize)

	detailJSON, err := common.Marshal(adminLogs[0].ChannelDetail)
	require.NoError(t, err)
	detailPayload := string(detailJSON)
	require.NotContains(t, detailPayload, "sk-hidden")
	require.NotContains(t, detailPayload, "org-hidden")
	require.NotContains(t, detailPayload, `"key"`)
	require.NotContains(t, detailPayload, "openai_organization")
}

func TestGetLogsCanFilterEmptyModelName(t *testing.T) {
	truncateTables(t)

	require.NoError(t, LOG_DB.Create([]Log{
		{
			UserId:    101,
			Username:  "target-user",
			CreatedAt: 1714550400,
			Type:      LogTypeConsume,
			Content:   "empty model",
			ModelName: "",
			TokenName: "token-a",
			Group:     "default",
			RequestId: "req-empty",
			Other:     "{}",
		},
		{
			UserId:    101,
			Username:  "target-user",
			CreatedAt: 1714550401,
			Type:      LogTypeConsume,
			Content:   "named model",
			ModelName: "gpt-5.5",
			TokenName: "token-a",
			Group:     "default",
			RequestId: "req-named",
			Other:     "{}",
		},
	}).Error)

	adminLogs, total, err := GetAllLogs(LogTypeConsume, 0, 0, "", true, "", "", 0, 10, 0, "", "", "", false, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, adminLogs, 1)
	require.Equal(t, "", adminLogs[0].ModelName)
	require.Equal(t, "req-empty", adminLogs[0].RequestId)

	userLogs, total, err := GetUserLogs(101, LogTypeConsume, 0, 0, "", true, "", 0, 10, "", "", "", false, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, userLogs, 1)
	require.Equal(t, "", userLogs[0].ModelName)
	require.Equal(t, "req-empty", userLogs[0].RequestId)
}

func TestGetLogsCanFilterUpstreamRequestId(t *testing.T) {
	truncateTables(t)

	require.NoError(t, LOG_DB.Create([]Log{
		{
			UserId:            101,
			Username:          "target-user",
			CreatedAt:         1714550400,
			Type:              LogTypeConsume,
			Content:           "first",
			ModelName:         "gpt-5.5",
			TokenName:         "token-a",
			Group:             "default",
			RequestId:         "local-a",
			UpstreamRequestId: "upstream-a",
			Other:             "{}",
		},
		{
			UserId:            101,
			Username:          "target-user",
			CreatedAt:         1714550401,
			Type:              LogTypeConsume,
			Content:           "second",
			ModelName:         "gpt-5.5",
			TokenName:         "token-a",
			Group:             "default",
			RequestId:         "local-b",
			UpstreamRequestId: "upstream-b",
			Other:             "{}",
		},
	}).Error)

	adminLogs, total, err := GetAllLogs(LogTypeConsume, 0, 0, "", false, "", "", 0, 10, 0, "", "", "upstream-a", false, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, adminLogs, 1)
	require.Equal(t, "local-a", adminLogs[0].RequestId)
	require.Equal(t, "upstream-a", adminLogs[0].UpstreamRequestId)

	userLogs, total, err := GetUserLogs(101, LogTypeConsume, 0, 0, "", false, "", 0, 10, "", "", "upstream-b", false, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, userLogs, 1)
	require.Equal(t, "local-b", userLogs[0].RequestId)
	require.Equal(t, "upstream-b", userLogs[0].UpstreamRequestId)
}

func TestRecordConsumeLogCopiesUpstreamRequestIdFromOther(t *testing.T) {
	truncateTables(t)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set("username", "target-user")
	c.Set(common.RequestIdKey, "local-req")

	RecordConsumeLog(c, 101, RecordConsumeLogParams{
		ChannelId:        24,
		PromptTokens:     1,
		CompletionTokens: 2,
		ModelName:        "gpt-5.5",
		TokenName:        "token-a",
		Quota:            100,
		Content:          "ok",
		TokenId:          7,
		Group:            "default",
		Other: map[string]interface{}{
			"upstream_request_id": "upstream-from-other",
		},
	})

	var stored Log
	require.NoError(t, LOG_DB.Last(&stored).Error)
	require.Equal(t, "local-req", stored.RequestId)
	require.Equal(t, "upstream-from-other", stored.UpstreamRequestId)
}

func TestRecordConsumeLogUsesContextSettingForIP(t *testing.T) {
	truncateTables(t)

	user := &User{
		Id:          101,
		Username:    "target-user",
		Password:    "password123",
		DisplayName: "target-user",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
	}
	user.SetSetting(dto.UserSetting{RecordIpLog: false})
	require.NoError(t, DB.Create(user).Error)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Request.RemoteAddr = "203.0.113.10:1234"
	c.Set("username", "target-user")
	common.SetContextKey(c, constant.ContextKeyUserSetting, dto.UserSetting{RecordIpLog: true})

	RecordConsumeLog(c, 101, RecordConsumeLogParams{
		ChannelId:        24,
		PromptTokens:     1,
		CompletionTokens: 2,
		ModelName:        "gpt-5.5",
		TokenName:        "token-a",
		Quota:            100,
		Content:          "ok",
		TokenId:          7,
		Group:            "default",
	})

	var stored Log
	require.NoError(t, LOG_DB.Last(&stored).Error)
	require.Equal(t, "203.0.113.10", stored.Ip)
}

func TestRecordConsumeLogContextSettingCanDisableStoredIP(t *testing.T) {
	truncateTables(t)

	user := &User{
		Id:          103,
		Username:    "target-user-disabled",
		Password:    "password123",
		DisplayName: "target-user-disabled",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
	}
	user.SetSetting(dto.UserSetting{RecordIpLog: true})
	require.NoError(t, DB.Create(user).Error)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Request.RemoteAddr = "203.0.113.12:1234"
	c.Set("username", "target-user-disabled")
	common.SetContextKey(c, constant.ContextKeyUserSetting, dto.UserSetting{RecordIpLog: false})

	RecordConsumeLog(c, 103, RecordConsumeLogParams{
		ChannelId:        24,
		PromptTokens:     1,
		CompletionTokens: 2,
		ModelName:        "gpt-5.5",
		TokenName:        "token-a",
		Quota:            100,
		Content:          "ok",
		TokenId:          7,
		Group:            "default",
	})

	var stored Log
	require.NoError(t, LOG_DB.Last(&stored).Error)
	require.Empty(t, stored.Ip)
}

func TestRecordConsumeLogFallsBackToStoredSettingForIP(t *testing.T) {
	truncateTables(t)

	user := &User{
		Id:          102,
		Username:    "fallback-user",
		Password:    "password123",
		DisplayName: "fallback-user",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
	}
	user.SetSetting(dto.UserSetting{RecordIpLog: true})
	require.NoError(t, DB.Create(user).Error)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Request.RemoteAddr = "203.0.113.11:1234"
	c.Set("username", "fallback-user")

	RecordConsumeLog(c, 102, RecordConsumeLogParams{
		ChannelId:        24,
		PromptTokens:     1,
		CompletionTokens: 2,
		ModelName:        "gpt-5.5",
		TokenName:        "token-a",
		Quota:            100,
		Content:          "ok",
		TokenId:          7,
		Group:            "default",
	})

	var stored Log
	require.NoError(t, LOG_DB.Last(&stored).Error)
	require.Equal(t, "203.0.113.11", stored.Ip)
}

func TestRecordConsumeLogDoesNotRecordIPWhenUserSettingMissing(t *testing.T) {
	truncateTables(t)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Request.RemoteAddr = "203.0.113.13:1234"
	c.Set("username", "missing-user")

	RecordConsumeLog(c, 999991, RecordConsumeLogParams{
		ChannelId:        24,
		PromptTokens:     1,
		CompletionTokens: 2,
		ModelName:        "gpt-5.5",
		TokenName:        "token-a",
		Quota:            100,
		Content:          "ok",
		TokenId:          7,
		Group:            "default",
	})

	var stored Log
	require.NoError(t, LOG_DB.Last(&stored).Error)
	require.Equal(t, 999991, stored.UserId)
	require.Empty(t, stored.Ip)
}

func TestRecordErrorLogUsesContextSettingForIP(t *testing.T) {
	truncateTables(t)

	user := &User{
		Id:          104,
		Username:    "error-user",
		Password:    "password123",
		DisplayName: "error-user",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
	}
	user.SetSetting(dto.UserSetting{RecordIpLog: false})
	require.NoError(t, DB.Create(user).Error)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Request.RemoteAddr = "203.0.113.20:1234"
	c.Set("username", "error-user")
	common.SetContextKey(c, constant.ContextKeyUserSetting, dto.UserSetting{RecordIpLog: true})

	RecordErrorLog(c, 104, 24, "gpt-5.5", "token-a", "upstream failed", 7, 1, true, "default", nil)

	var stored Log
	require.NoError(t, LOG_DB.Last(&stored).Error)
	require.Equal(t, LogTypeError, stored.Type)
	require.Equal(t, "203.0.113.20", stored.Ip)
}

func TestRecordErrorLogContextSettingCanDisableStoredIP(t *testing.T) {
	truncateTables(t)

	user := &User{
		Id:          105,
		Username:    "error-user-disabled",
		Password:    "password123",
		DisplayName: "error-user-disabled",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
	}
	user.SetSetting(dto.UserSetting{RecordIpLog: true})
	require.NoError(t, DB.Create(user).Error)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Request.RemoteAddr = "203.0.113.21:1234"
	c.Set("username", "error-user-disabled")
	common.SetContextKey(c, constant.ContextKeyUserSetting, dto.UserSetting{RecordIpLog: false})

	RecordErrorLog(c, 105, 24, "gpt-5.5", "token-a", "upstream failed", 7, 1, true, "default", nil)

	var stored Log
	require.NoError(t, LOG_DB.Last(&stored).Error)
	require.Equal(t, LogTypeError, stored.Type)
	require.Empty(t, stored.Ip)
}

func TestRecordErrorLogFallsBackToStoredSettingForIP(t *testing.T) {
	truncateTables(t)

	user := &User{
		Id:          106,
		Username:    "error-fallback-user",
		Password:    "password123",
		DisplayName: "error-fallback-user",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
	}
	user.SetSetting(dto.UserSetting{RecordIpLog: true})
	require.NoError(t, DB.Create(user).Error)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Request.RemoteAddr = "203.0.113.22:1234"
	c.Set("username", "error-fallback-user")

	RecordErrorLog(c, 106, 24, "gpt-5.5", "token-a", "upstream failed", 7, 1, true, "default", nil)

	var stored Log
	require.NoError(t, LOG_DB.Last(&stored).Error)
	require.Equal(t, LogTypeError, stored.Type)
	require.Equal(t, "203.0.113.22", stored.Ip)
}

func seedExplicitWildcardLogFilters(t *testing.T) {
	t.Helper()
	require.NoError(t, LOG_DB.Create([]Log{
		{
			UserId:    101,
			Username:  "alice",
			CreatedAt: 1714550400,
			Type:      LogTypeConsume,
			Content:   "exact",
			ModelName: "gpt-5",
			TokenName: "token-a",
			Group:     "default",
			RequestId: "req-exact",
			Other:     "{}",
		},
		{
			UserId:    102,
			Username:  "alice-extra",
			CreatedAt: 1714550401,
			Type:      LogTypeConsume,
			Content:   "wildcard",
			ModelName: "gpt-5-mini",
			TokenName: "token-a-extra",
			Group:     "default",
			RequestId: "req-wildcard",
			Other:     "{}",
		},
	}).Error)
}

func TestGetAllLogsTextFiltersUseExplicitWildcardsOnly(t *testing.T) {
	truncateTables(t)
	seedExplicitWildcardLogFilters(t)

	logs, total, err := GetAllLogs(LogTypeConsume, 0, 0, "gpt-5", false, "", "", 0, 10, 0, "", "", "", false, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, logs, 1)
	require.Equal(t, "req-exact", logs[0].RequestId)

	logs, total, err = GetAllLogs(LogTypeConsume, 0, 0, "gpt-5%", false, "", "", 0, 10, 0, "", "", "", false, false)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Len(t, logs, 2)

	logs, total, err = GetAllLogs(LogTypeConsume, 0, 0, "", false, "alice%", "", 0, 10, 0, "", "", "", false, false)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Len(t, logs, 2)

	logs, total, err = GetAllLogs(LogTypeConsume, 0, 0, "", false, "", "token-a%", 0, 10, 0, "", "", "", false, false)
	require.NoError(t, err)
	require.EqualValues(t, 0, total)
	require.Empty(t, logs)
}

func TestDestructiveLogFiltersKeepUsernameExact(t *testing.T) {
	truncateTables(t)
	seedExplicitWildcardLogFilters(t)

	deleted, err := DeleteLogsByFilter(
		context.Background(),
		LogFilter{
			LogType:  LogTypeConsume,
			Username: "alice%",
		},
	)
	require.NoError(t, err)
	require.EqualValues(t, 0, deleted)

	var remaining int64
	require.NoError(t, LOG_DB.Model(&Log{}).Count(&remaining).Error)
	require.EqualValues(t, 2, remaining)
}

func TestGetAllLogsCapsExpensiveTotalCount(t *testing.T) {
	truncateTables(t)

	logs := make([]Log, 0, logSearchCountLimit+1)
	for i := 0; i < logSearchCountLimit+1; i++ {
		logs = append(logs, Log{
			UserId:    101,
			Username:  "target-user",
			CreatedAt: int64(1714550400 + i),
			Type:      LogTypeConsume,
			Content:   "consume",
			ModelName: "gpt-5.5",
			TokenName: "token-a",
			Group:     "default",
			RequestId: "req-count",
			Other:     "{}",
		})
	}
	require.NoError(t, LOG_DB.CreateInBatches(logs, 500).Error)

	adminLogs, total, err := GetAllLogs(LogTypeConsume, 0, 0, "", false, "", "", 0, 10, 0, "", "", "", false, false)
	require.NoError(t, err)
	require.EqualValues(t, logSearchCountLimit, total)
	require.Len(t, adminLogs, 10)
}

func TestGetAllLogsFastPageSkipsExpensiveTotalCount(t *testing.T) {
	truncateTables(t)

	require.NoError(t, LOG_DB.Create([]Log{
		{
			UserId:    101,
			Username:  "target-user",
			CreatedAt: 1714550400,
			Type:      LogTypeConsume,
			Content:   "consume-old",
			ModelName: "gpt-5.5",
			TokenName: "token-a",
			Group:     "default",
			RequestId: "req-fast-1",
			Other:     "{}",
		},
		{
			UserId:    101,
			Username:  "target-user",
			CreatedAt: 1714550401,
			Type:      LogTypeConsume,
			Content:   "consume-mid",
			ModelName: "gpt-5.5",
			TokenName: "token-a",
			Group:     "default",
			RequestId: "req-fast-2",
			Other:     "{}",
		},
		{
			UserId:    101,
			Username:  "target-user",
			CreatedAt: 1714550402,
			Type:      LogTypeConsume,
			Content:   "consume-new",
			ModelName: "gpt-5.5",
			TokenName: "token-a",
			Group:     "default",
			RequestId: "req-fast-3",
			Other:     "{}",
		},
	}).Error)

	adminLogs, total, err := GetAllLogs(LogTypeConsume, 0, 0, "", false, "", "", 0, 2, 0, "", "", "", true, false)
	require.NoError(t, err)
	require.EqualValues(t, 3, total)
	require.Len(t, adminLogs, 2)
	require.Equal(t, "consume-new", adminLogs[0].Content)
	require.Equal(t, "consume-mid", adminLogs[1].Content)

	userLogs, total, err := GetUserLogs(101, LogTypeConsume, 0, 0, "", false, "", 2, 2, "", "", "", true, false)
	require.NoError(t, err)
	require.EqualValues(t, 3, total)
	require.Len(t, userLogs, 1)
	require.Equal(t, "consume-old", userLogs[0].Content)
}

func TestGetAllLogsFastPageNormalizesInvalidPageSize(t *testing.T) {
	truncateTables(t)

	require.NoError(t, LOG_DB.Create(&Log{
		UserId:    101,
		Username:  "target-user",
		CreatedAt: 1714550400,
		Type:      LogTypeConsume,
		Content:   "consume",
		ModelName: "gpt-5.5",
		TokenName: "token-a",
		Group:     "default",
		RequestId: "req-invalid-size",
		Other:     "{}",
	}).Error)

	require.NotPanics(t, func() {
		adminLogs, total, err := GetAllLogs(LogTypeConsume, 0, 0, "", false, "", "", 0, -1, 0, "", "", "", true, false)
		require.NoError(t, err)
		require.EqualValues(t, 1, total)
		require.Len(t, adminLogs, 1)
		require.Equal(t, "req-invalid-size", adminLogs[0].RequestId)
	})
}

func TestGetAllLogsFastPageNormalizesNegativeStartIndex(t *testing.T) {
	truncateTables(t)

	require.NoError(t, LOG_DB.Create(&Log{
		UserId:    101,
		Username:  "target-user",
		CreatedAt: 1714550400,
		Type:      LogTypeConsume,
		Content:   "consume",
		ModelName: "gpt-5.5",
		TokenName: "token-a",
		Group:     "default",
		RequestId: "req-negative-start",
		Other:     "{}",
	}).Error)

	adminLogs, total, err := GetAllLogs(LogTypeConsume, 0, 0, "", false, "", "", -10, 1, 0, "", "", "", true, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, adminLogs, 1)
	require.Equal(t, "req-negative-start", adminLogs[0].RequestId)
}

func TestGetAllLogsCompactOmitsHeavyFields(t *testing.T) {
	truncateTables(t)

	baseURL := "https://upstream.example"
	require.NoError(t, DB.Create(&Channel{
		Id:      301,
		Type:    constant.ChannelTypeOpenAI,
		Status:  common.ChannelStatusEnabled,
		Name:    "mynav-primary",
		BaseURL: &baseURL,
		Group:   "default",
		Models:  "gpt-5.5",
	}).Error)
	require.NoError(t, LOG_DB.Create(&Log{
		UserId:           101,
		Username:         "target-user",
		CreatedAt:        1714550400,
		Type:             LogTypeConsume,
		Content:          "consume payload",
		ModelName:        "gpt-5.5",
		TokenName:        "token-a",
		Quota:            123,
		PromptTokens:     45,
		CompletionTokens: 6,
		ChannelId:        301,
		Group:            "default",
		RequestId:        "req-compact",
		Other:            `{"large":"payload"}`,
	}).Error)

	adminLogs, total, err := GetAllLogs(LogTypeConsume, 0, 0, "", false, "", "", 0, 10, 0, "", "", "", true, true)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, adminLogs, 1)
	require.Equal(t, "target-user", adminLogs[0].Username)
	require.Equal(t, "gpt-5.5", adminLogs[0].ModelName)
	require.Equal(t, "token-a", adminLogs[0].TokenName)
	require.Equal(t, 123, adminLogs[0].Quota)
	require.Equal(t, 45, adminLogs[0].PromptTokens)
	require.Equal(t, 6, adminLogs[0].CompletionTokens)
	require.Equal(t, 301, adminLogs[0].ChannelId)
	require.Equal(t, "default", adminLogs[0].Group)
	require.Equal(t, "req-compact", adminLogs[0].RequestId)
	require.Empty(t, adminLogs[0].Content)
	require.Empty(t, adminLogs[0].Other)
	require.Empty(t, adminLogs[0].ChannelName)
	require.Nil(t, adminLogs[0].ChannelDetail)
}
