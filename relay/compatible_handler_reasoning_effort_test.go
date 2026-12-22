package relay

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

// max 档落到只认 thinking.budget_tokens 的渠道时，同一个请求换一个 OpenAI 型渠道
// 可能成功。此前这类转换失败被统一包成 500 + SkipRetry，客户端只会看到服务端错误
// 并且不会降级，于是反复重试（ZCode 重试了 10 次）。
func TestConvertOpenAIRequestErrorEffortUnsupportedByModelIsRetryableClientError(t *testing.T) {
	err := fmt.Errorf("%w: 模型 claude-sonnet-4-5 无法承载 max",
		relaycommon.ErrReasoningEffortUnsupportedByModel)

	apiErr := convertOpenAIRequestError(err)
	require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	require.Equal(t, types.ErrorCodeInvalidRequest, apiErr.GetErrorCode())
	require.False(t, types.IsSkipRetryError(apiErr), "必须允许降级到其他渠道")
}

// 档位本身不在取值表里，换渠道也不会变好，按客户端错误直接终止。
func TestConvertOpenAIRequestErrorInvalidEffortSkipsRetry(t *testing.T) {
	err := fmt.Errorf("%w: %q", relaycommon.ErrReasoningEffortInvalid, "turbo")

	apiErr := convertOpenAIRequestError(err)
	require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	require.Equal(t, types.ErrorCodeInvalidRequest, apiErr.GetErrorCode())
	require.True(t, types.IsSkipRetryError(apiErr))
}

// 其它转换失败保持既有语义，不随本次改动扩大范围。
func TestConvertOpenAIRequestErrorKeepsLegacyConversionSemantics(t *testing.T) {
	apiErr := convertOpenAIRequestError(errors.New("unsupported protocol"))

	require.Equal(t, types.ErrorCodeConvertRequestFailed, apiErr.GetErrorCode())
	require.True(t, types.IsSkipRetryError(apiErr))
}
