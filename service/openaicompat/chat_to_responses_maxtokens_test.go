package openaicompat

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// Chat->Responses 桥接的 max_output_tokens 必须与网关自身的 GetMaxTokens
// 语义一致：同时提供两个字段时，max_completion_tokens 优先。取两者最大值
// 会把请求的 10 token 上限放大到 100 并产生额外费用。
func TestChatToResponsesMaxTokensPrefersCompletionTokens(t *testing.T) {
	request := &dto.GeneralOpenAIRequest{
		Model:               "gpt-5",
		MaxTokens:           common.GetPointer(uint(100)),
		MaxCompletionTokens: common.GetPointer(uint(10)),
	}
	converted, err := ChatCompletionsRequestToResponsesRequest(request)
	require.NoError(t, err)
	require.NotNil(t, converted.MaxOutputTokens)
	require.Equal(t, uint(10), *converted.MaxOutputTokens, "max_completion_tokens must win, matching GetMaxTokens")
	require.Equal(t, uint(10), request.GetMaxTokens())
}

func TestChatToResponsesMaxTokensFallsBackWhenCompletionAbsent(t *testing.T) {
	request := &dto.GeneralOpenAIRequest{Model: "gpt-5", MaxTokens: common.GetPointer(uint(100))}
	converted, err := ChatCompletionsRequestToResponsesRequest(request)
	require.NoError(t, err)
	require.NotNil(t, converted.MaxOutputTokens)
	require.Equal(t, uint(100), *converted.MaxOutputTokens)
}
