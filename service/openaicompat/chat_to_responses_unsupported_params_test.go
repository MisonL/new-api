package openaicompat

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/require"
)

// Responses API 没有 stop / frequency_penalty / presence_penalty / seed。
// 桥接静默丢弃会让客户端以为约束生效（stop 尤其明显：输出内容不同）。
func TestChatToResponsesRejectsUnsupportedSamplingParams(t *testing.T) {
	cases := map[string]func(*dto.GeneralOpenAIRequest){
		"stop":              func(r *dto.GeneralOpenAIRequest) { r.Stop = []string{"###"} },
		"frequency_penalty": func(r *dto.GeneralOpenAIRequest) { r.FrequencyPenalty = common.GetPointer(0.5) },
		"presence_penalty":  func(r *dto.GeneralOpenAIRequest) { r.PresencePenalty = common.GetPointer(0.5) },
		"seed":              func(r *dto.GeneralOpenAIRequest) { r.Seed = common.GetPointer(42.0) },
	}
	for name, mutate := range cases {
		request := &dto.GeneralOpenAIRequest{Model: "gpt-5"}
		mutate(request)
		_, err := ChatCompletionsRequestToResponsesRequest(request)
		require.Error(t, err, "%s must be rejected instead of silently dropped", name)
		require.Contains(t, err.Error(), name)
	}
}

func TestChatToResponsesAllowsEmptyStop(t *testing.T) {
	for _, stop := range []any{nil, "", []string{}, []any{}} {
		request := &dto.GeneralOpenAIRequest{Model: "gpt-5", Stop: stop}
		_, err := ChatCompletionsRequestToResponsesRequest(request)
		require.NoError(t, err)
	}
}
