package claudemessages

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

// TestResponseClaude2OpenAINormalizesMissingToolUseInput keeps the baseline
// contract: a tool_use block without an input object still has to reach the
// client as an empty JSON object, not as the literal "null".
func TestResponseClaude2OpenAINormalizesMissingToolUseInput(t *testing.T) {
	response := &dto.ClaudeResponse{
		Id:    "msg_1",
		Type:  "message",
		Role:  "assistant",
		Model: "claude-x",
		Content: []dto.ClaudeMediaMessage{
			{Type: "tool_use", Id: "call_1", Name: "lookup"},
		},
		StopReason: "tool_use",
	}

	converted := ResponseClaude2OpenAI(response)

	require.NotNil(t, converted)
	require.Len(t, converted.Choices, 1)
	toolCalls := converted.Choices[0].Message.ParseToolCalls()
	require.Len(t, toolCalls, 1)
	require.Equal(t, "{}", toolCalls[0].Function.Arguments)
}
