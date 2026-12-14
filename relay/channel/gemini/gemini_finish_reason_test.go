package gemini

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/stretchr/testify/require"
)

// Gemini 的 finishReason 是封闭枚举，文档中每个值都有明确语义；OpenAI 只有
// stop/length/tool_calls/content_filter/function_call。映射要覆盖文档枚举，
// 只有真正未知（未来新增）的值才保持 fail-closed 报错。
func TestGeminiFinishReasonMapsDocumentedValues(t *testing.T) {
	cases := map[string]string{
		"STOP":                      constant.FinishReasonStop,
		"FINISH_REASON_UNSPECIFIED": constant.FinishReasonStop,
		"LANGUAGE":                  constant.FinishReasonStop,
		"MAX_TOKENS":                constant.FinishReasonLength,
		"SAFETY":                    constant.FinishReasonContentFilter,
		"RECITATION":                constant.FinishReasonContentFilter,
		"BLOCKLIST":                 constant.FinishReasonContentFilter,
		"PROHIBITED_CONTENT":        constant.FinishReasonContentFilter,
		"SPII":                      constant.FinishReasonContentFilter,
		"OTHER":                     constant.FinishReasonContentFilter,
		"IMAGE_SAFETY":              constant.FinishReasonContentFilter,
	}
	for reason, want := range cases {
		got, err := geminiFinishReasonToOpenAI(reason)
		require.NoError(t, err, "finishReason %s 应当可以映射", reason)
		require.NotNil(t, got, "finishReason %s", reason)
		require.Equal(t, want, *got, "finishReason %s", reason)
	}
}

// MALFORMED_FUNCTION_CALL 不属于任何 OpenAI 枚举：工具调用本身不可用，按成功
// 收尾会让客户端拿着残缺的工具循环继续，属于伪成功。它保持报错，错误信息必须
// 带原始 finishReason，便于定位。
func TestGeminiFinishReasonMalformedFunctionCallStaysFailed(t *testing.T) {
	_, err := geminiFinishReasonToOpenAI("MALFORMED_FUNCTION_CALL")
	require.Error(t, err)
	require.Contains(t, err.Error(), "MALFORMED_FUNCTION_CALL")
}

// 未知（未来新增）的枚举值同样 fail-closed，不能静默当成 stop。
func TestGeminiFinishReasonUnknownValueStaysFailed(t *testing.T) {
	_, err := geminiFinishReasonToOpenAI("FUTURE_REASON")
	require.Error(t, err)
}

// 流因未知 finishReason 被回调停止时，StreamStatus 必须保留真实原因；此前这里
// 记录的是通用文案 "gemini callback stopped"，日志上完全看不出是哪个
// finishReason 导致的失败。
func TestGeminiStreamStopReasonKeepsConversionError(t *testing.T) {
	body := geminiChunk("partial text", "", "") + geminiChunk("", "MALFORMED_FUNCTION_CALL", "")
	info, apiErr := runGeminiStreamRaw(t, body)

	require.NotNil(t, apiErr, "MALFORMED_FUNCTION_CALL 不能按成功返回")
	require.Contains(t, apiErr.Error(), "MALFORMED_FUNCTION_CALL")
	require.NotNil(t, info.StreamStatus)
	require.Error(t, info.StreamStatus.EndError)
	require.Contains(t, info.StreamStatus.EndError.Error(), "MALFORMED_FUNCTION_CALL",
		"stream status 必须记录真实停止原因，实际为 %q", info.StreamStatus.EndError.Error())
}
