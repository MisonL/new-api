package common

import (
	"net/http"
	"net/http/httptest"
	"testing"

	rootcommon "github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// RelayInfo 是 convmeta.Meta 的唯一宿主实现，relaykit 的转换器只经由这个接口
// 读协议状态。这里的用例把「接口方法在 nil 接收者下安全」「快照语义」和
// 「换渠道后快照必须重建」三条判据钉住。

func TestRelayInfoMetaAccessorsAreNilSafe(t *testing.T) {
	var info *RelayInfo

	require.Equal(t, "", info.GetOriginModelName())
	require.Equal(t, "", info.GetUpstreamModelName())
	require.False(t, info.HasChannelMeta())
	require.Equal(t, 0, info.GetChannelID())
	require.Equal(t, 0, info.GetChannelType())
	require.False(t, info.GetIsStream())
	require.Equal(t, "", info.GetReasoningEffort())
	require.Nil(t, info.ReasoningState())
	require.Equal(t, 0, info.GetSendResponseCount())
	require.NotNil(t, info.ConvOptions())
	require.NotNil(t, info.EnsureClaudeConvertInfo())

	// nil 接收者上的写方法不得 panic。
	info.SetReasoningEffort("high")
	info.IncrSendResponseCount()
	info.AppendRequestConversion(types.RelayFormatOpenAI)
}

func TestRelayInfoMetaReadsChannelScopedState(t *testing.T) {
	info := &RelayInfo{
		OriginModelName:   "gpt-5.5",
		ReasoningEffort:   "high",
		SendResponseCount: 2,
		ChannelMeta: &ChannelMeta{
			ChannelType:       constant.ChannelTypeOpenAI,
			ChannelId:         42,
			UpstreamModelName: "gpt-5.5-thinking",
		},
	}

	require.Equal(t, "gpt-5.5", info.GetOriginModelName())
	require.True(t, info.HasChannelMeta())
	require.Equal(t, 42, info.GetChannelID())
	require.Equal(t, constant.ChannelTypeOpenAI, info.GetChannelType())
	require.Equal(t, "gpt-5.5-thinking", info.GetUpstreamModelName())
	require.Equal(t, "high", info.GetReasoningEffort())
	require.Equal(t, 2, info.GetSendResponseCount())

	info.SetReasoningEffort("  low  ")
	require.Equal(t, "low", info.GetReasoningEffort())

	info.IncrSendResponseCount()
	require.Equal(t, 3, info.GetSendResponseCount())

	state := &dto.ReasoningConversionState{Effort: "medium"}
	info.ReasoningConversion = state
	require.Same(t, state, info.ReasoningState())
}

func TestRelayInfoEnsureClaudeConvertInfoKeepsOneInstance(t *testing.T) {
	info := &RelayInfo{}

	first := info.EnsureClaudeConvertInfo()
	require.NotNil(t, first)
	require.Equal(t, convmeta.LastMessageTypeNone, first.LastMessagesType)
	require.Same(t, first, info.EnsureClaudeConvertInfo())
}

func TestRelayInfoConvOptionsIsCachedWithinOneSession(t *testing.T) {
	info := &RelayInfo{
		ChannelMeta: &ChannelMeta{ChannelType: constant.ChannelTypeOpenAI},
	}

	first := info.ConvOptions()
	require.NotNil(t, first)
	require.False(t, first.OpenRouterDialect)
	require.Same(t, first, info.ConvOptions())
}

func TestInitChannelMetaRebuildsConvOptionsForTheNewChannel(t *testing.T) {
	prevMode := gin.Mode()
	t.Cleanup(func() {
		gin.SetMode(prevMode)
	})
	gin.SetMode(gin.TestMode)

	newContext := func(channelType int, toolLossPolicy string) *gin.Context {
		w := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(w)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		rootcommon.SetContextKey(ctx, constant.ContextKeyChannelType, channelType)
		rootcommon.SetContextKey(ctx, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{
			ToolLossPolicy: toolLossPolicy,
		})
		return ctx
	}

	info := &RelayInfo{}
	info.InitChannelMeta(newContext(constant.ChannelTypeOpenRouter, "safe"))

	options := info.ConvOptions()
	require.True(t, options.OpenRouterDialect)
	require.Equal(t, types.ConversionLossPolicySafe, options.ToolLossPolicy)
	firstSnapshot := options

	// 换渠道重试：快照必须重建，不能读到上一个渠道的 OpenRouterDialect 与工具损失策略。
	info.InitChannelMeta(newContext(constant.ChannelTypeOpenAI, "allow"))

	rebuilt := info.ConvOptions()
	require.NotSame(t, firstSnapshot, rebuilt)
	require.False(t, rebuilt.OpenRouterDialect)
	require.Equal(t, types.ConversionLossPolicyAllow, rebuilt.ToolLossPolicy)
}
