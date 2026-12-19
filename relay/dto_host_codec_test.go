package relay

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// The relaykit module runs its own tests against the standard library JSON
// codec, while production parses these DTOs with the host codec
// (encoding/json/v2 semantics installed by common/json.go). These tests run
// the same zero-value contract through the host codec so the production path
// is covered.

func TestHostCodecPreservesExplicitZeroValues(t *testing.T) {
	raw := []byte(`{
		"model":"gpt-4.1",
		"stream":false,
		"max_tokens":0,
		"max_completion_tokens":0,
		"top_p":0,
		"top_k":0,
		"n":0,
		"frequency_penalty":0,
		"presence_penalty":0,
		"seed":0,
		"logprobs":false,
		"top_logprobs":0,
		"dimensions":0,
		"return_images":false,
		"return_related_questions":false
	}`)

	var request dto.GeneralOpenAIRequest
	require.NoError(t, common.Unmarshal(raw, &request))
	encoded, err := common.Marshal(request)
	require.NoError(t, err)

	for _, key := range []string{
		"stream", "max_tokens", "max_completion_tokens", "top_p", "top_k", "n",
		"frequency_penalty", "presence_penalty", "seed", "logprobs",
		"top_logprobs", "dimensions", "return_images", "return_related_questions",
	} {
		require.True(t, gjson.GetBytes(encoded, key).Exists(), "%s must survive the host codec round trip", key)
	}
}

func TestHostCodecPreservesResponsesExplicitZeroValues(t *testing.T) {
	raw := []byte(`{
		"model":"gpt-4.1",
		"max_output_tokens":0,
		"max_tool_calls":0,
		"stream":false,
		"top_p":0
	}`)

	var request dto.OpenAIResponsesRequest
	require.NoError(t, common.Unmarshal(raw, &request))
	encoded, err := common.Marshal(request)
	require.NoError(t, err)

	for _, key := range []string{"max_output_tokens", "max_tool_calls", "stream", "top_p"} {
		require.True(t, gjson.GetBytes(encoded, key).Exists(), "%s must survive the host codec round trip", key)
	}
}
