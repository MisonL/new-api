package toolconv

import (
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/require"
)

// The Claude attach path is what the production request pipeline uses for
// chat → Claude: extractOpenAIChatRequest moves tools/tool_choice out of the
// request, and attachClaudeRequest writes them back onto the converted
// request. Local patch P-4.31/P-4.32 keeps the host's strict semantics there.

func claudeAttachRequest() *dto.ClaudeRequest {
	maxTokens := uint(1024)
	return &dto.ClaudeRequest{Model: "claude-sonnet-4-5", MaxTokens: &maxTokens}
}

func TestAttachClaudeRequestPreservesToolSchemaOrderAndType(t *testing.T) {
	set := Set{
		Source: types.RelayFormatOpenAI,
		Definitions: []Definition{{
			Kind:      KindFunction,
			Execution: ExecutionClient,
			Function: &Function{
				Name: "create_record",
				Parameters: json.RawMessage(
					`{"properties":{"beta":{"type":"string"},"alpha":{"type":"string"}},"required":["beta"]}`),
			},
		}},
	}

	value, _, err := AttachRequest(types.RelayFormatClaude, claudeAttachRequest(), set, &convmeta.Options{})
	require.NoError(t, err)
	target, ok := value.(*dto.ClaudeRequest)
	require.True(t, ok)
	tools, ok := target.Tools.([]any)
	require.True(t, ok)
	require.Len(t, tools, 1)
	tool, ok := tools[0].(*dto.Tool)
	require.True(t, ok)
	require.Equal(t,
		`{"type":"object","properties":{"beta":{"type":"string"},"alpha":{"type":"string"}},"required":["beta"]}`,
		string(tool.InputSchema))
}

func TestAttachClaudeRequestRejectsInvalidToolSchemaAndName(t *testing.T) {
	cases := []struct {
		name       string
		toolName   string
		parameters any
		wantErr    string
	}{
		{"non-object parameters", "probe", json.RawMessage(`["nope"]`), "must be a JSON object"},
		{"null type", "probe", json.RawMessage(`{"type":null}`), "parameters.type must be a string"},
		{"array type", "probe", json.RawMessage(`{"type":"array"}`), `parameters.type must be "object"`},
		{"missing name", " ", json.RawMessage(`{"type":"object"}`), "tool name is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			set := Set{
				Source: types.RelayFormatOpenAI,
				Definitions: []Definition{{
					Kind:      KindFunction,
					Execution: ExecutionClient,
					Function:  &Function{Name: tc.toolName, Parameters: tc.parameters},
				}},
			}
			_, _, err := AttachRequest(types.RelayFormatClaude, claudeAttachRequest(), set, &convmeta.Options{})
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestAttachClaudeRequestRejectsUnknownChatToolChoice(t *testing.T) {
	// An unrepresentable tool_choice must fail the conversion: silently
	// dropping it would run the request under the model's default policy.
	for _, choice := range []any{"sometimes", map[string]any{"type": "allowed_tools"}} {
		raw, err := kitutil.Marshal(choice)
		require.NoError(t, err)
		set := Set{
			Source: types.RelayFormatOpenAI,
			Definitions: []Definition{{
				Kind:      KindFunction,
				Execution: ExecutionClient,
				Function:  &Function{Name: "lookup", Parameters: json.RawMessage(`{"type":"object"}`)},
			}},
			Choice: &Choice{Mode: ChoiceOpaque, Raw: raw},
		}
		_, _, err = AttachRequest(types.RelayFormatClaude, claudeAttachRequest(), set, &convmeta.Options{})
		require.Error(t, err)
		require.Contains(t, err.Error(), "tool_choice")
	}
}

func TestAttachClaudeRequestKeepsLossDiagnosticForOtherSources(t *testing.T) {
	// Non-Chat sources keep upstream's loss-diagnostic behaviour: their opaque
	// choices describe hosted-tool policies with no host-side error precedent.
	set := Set{
		Source:      types.RelayFormatGemini,
		Definitions: []Definition{{Kind: KindFunction, Execution: ExecutionClient, Function: &Function{Name: "lookup", Parameters: json.RawMessage(`{"type":"object"}`)}}},
		Choice:      &Choice{Mode: ChoiceOpaque},
	}
	value, diagnostics, err := AttachRequest(types.RelayFormatClaude, claudeAttachRequest(), set, &convmeta.Options{})
	require.NoError(t, err)
	require.NotNil(t, value)
	require.Contains(t, codeList(diagnostics), "unsupported_tool_choice")
}

func codeList(diagnostics []types.ConversionDiagnostic) []string {
	codes := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		codes = append(codes, diagnostic.Code)
	}
	return codes
}
