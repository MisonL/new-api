package controller

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 失败日志必须能回答"错误发生在哪一层"：入站路径、上游请求路径（有值说明
// 请求确实发到了上游）、上下游模型名、请求转换链、参数覆盖审计。缺了这些，
// 网关侧转换失败、上游拒绝、参数覆盖拦截在日志里长得一模一样。
func TestProcessChannelErrorRecordsUpstreamDiagnosticFields(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}))

	previousErrorLogEnabled := constant.ErrorLogEnabled
	constant.ErrorLogEnabled = true
	t.Cleanup(func() { constant.ErrorLogEnabled = previousErrorLogEnabled })

	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	ctx.Set("id", 1)
	ctx.Set("token_name", "test-token")
	ctx.Set("original_model", "claude-sonnet-4-5-20250929")
	ctx.Set("token_id", 5)
	ctx.Set("group", "default")
	ctx.Set("channel_id", 222)
	ctx.Set("channel_name", "straitapi.com")
	ctx.Set("channel_type", constant.ChannelTypeOpenAI)
	ctx.Set("username", "test-user")
	common.SetContextKey(ctx, constant.ContextKeyRequestStartTime, time.Now())
	common.SetContextKey(ctx, constant.ContextKeyUserSetting, dto.UserSetting{RecordIpLog: false})

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "claude-sonnet-4-5-20250929",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeOpenAI,
			UpstreamModelName: "deepseek-v4.1-flash",
			IsModelMapped:     true,
		},
		UpstreamRequestPath:    "/v1/chat/completions",
		RequestConversionChain: []types.RelayFormat{types.RelayFormatClaude, types.RelayFormatOpenAI},
		ParamOverrideAudit:     []string{"set messages.1.reasoning_content = "},
	}
	processChannelError(
		ctx,
		relayInfo,
		types.ChannelError{ChannelId: 222, ChannelType: constant.ChannelTypeOpenAI},
		types.NewErrorWithStatusCode(errors.New("upstream rejected request"), types.ErrorCodeBadResponseStatusCode, http.StatusBadRequest),
	)

	var log model.Log
	require.NoError(t, db.Order("id DESC").First(&log).Error)
	var other map[string]interface{}
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))

	require.Equal(t, "/v1/messages", other["request_path"])
	require.Equal(t, "/v1/chat/completions", other["upstream_request_path"])
	require.Equal(t, "deepseek-v4.1-flash", other["upstream_model_name"])
	require.Equal(t, true, other["is_model_mapped"])
	require.Equal(t, []interface{}{"Claude Messages", "OpenAI Compatible"}, other["request_conversion"])
	require.Equal(t, []interface{}{"set messages.1.reasoning_content = "}, other["po"])
}

// 网关侧在发出上游请求之前就失败的路径（转换错误、参数覆盖拦截等）不写
// upstream_request_path：它的缺失本身就是"请求没到上游"的证据。
func TestProcessChannelErrorOmitsUpstreamPathWhenRequestNeverSent(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}))

	previousErrorLogEnabled := constant.ErrorLogEnabled
	constant.ErrorLogEnabled = true
	t.Cleanup(func() { constant.ErrorLogEnabled = previousErrorLogEnabled })

	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	ctx.Set("id", 1)
	ctx.Set("original_model", "deepseek-v4.1-flash")
	ctx.Set("channel_id", 222)
	ctx.Set("channel_name", "straitapi.com")
	ctx.Set("channel_type", constant.ChannelTypeOpenAI)
	common.SetContextKey(ctx, constant.ContextKeyRequestStartTime, time.Now())
	common.SetContextKey(ctx, constant.ContextKeyUserSetting, dto.UserSetting{RecordIpLog: false})

	relayInfo := &relaycommon.RelayInfo{
		OriginModelName: "deepseek-v4.1-flash",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeOpenAI,
			UpstreamModelName: "deepseek-v4.1-flash",
		},
		RequestConversionChain: []types.RelayFormat{types.RelayFormatClaude, types.RelayFormatOpenAI},
	}
	processChannelError(
		ctx,
		relayInfo,
		types.ChannelError{ChannelId: 222, ChannelType: constant.ChannelTypeOpenAI},
		types.NewErrorWithStatusCode(errors.New("conversion failed"), types.ErrorCodeBadResponseBody, http.StatusInternalServerError),
	)

	var log model.Log
	require.NoError(t, db.Order("id DESC").First(&log).Error)
	var other map[string]interface{}
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &other))

	require.Equal(t, "/v1/messages", other["request_path"])
	require.NotContains(t, other, "upstream_request_path")
	require.Equal(t, "deepseek-v4.1-flash", other["upstream_model_name"])
	require.NotContains(t, other, "is_model_mapped")
	require.Equal(t, []interface{}{"Claude Messages", "OpenAI Compatible"}, other["request_conversion"])
}
