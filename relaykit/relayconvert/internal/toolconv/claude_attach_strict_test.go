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

// Order preservation only applies to raw JSON parameters (json.RawMessage /
// []byte): the host HTTP path decodes tools[].function.parameters into
// map[string]any with common.Unmarshal, so the client's property order is
// already gone at decode time. This case pins the raw-input branch of the
// shared schema helper; strict type rejection is reachable with both shapes.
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

// Production-shape coverage for the Chat → Claude pipeline: ExtractRequest is
// what validates tool types, web_search_options.user_location and tool_choice
// before any converter runs.

func TestExtractChatRequestRejectsToolTypeWithoutNativePayload(t *testing.T) {
	_, _, err := ExtractRequest(types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{
		Model:    "claude-sonnet-4-5",
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
		Tools: []dto.ToolCallRequest{{
			Type:     "custom",
			Function: dto.FunctionRequest{Name: "lookup"},
		}},
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), `tools[0] has unsupported type "custom" without a native payload`)
}

func TestExtractChatRequestCarriesCustomToolPayloadAsHostedDefinition(t *testing.T) {
	// A non-function tool type that does carry the Responses "custom" payload is
	// accepted as a hosted definition (adopted upstream behaviour). Claude has no
	// verified mapping for file_search, so attach reports a loss diagnostic; the
	// default Allow policy keeps the request alive without the tool.
	_, set, err := ExtractRequest(types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{
		Model:    "claude-sonnet-4-5",
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
		Tools: []dto.ToolCallRequest{{
			Type:   "custom",
			Custom: json.RawMessage(`{"type":"file_search"}`),
		}},
	})
	require.NoError(t, err)
	require.Len(t, set.Definitions, 1)
	require.Equal(t, KindFileSearch, set.Definitions[0].Kind)

	value, diagnostics, err := AttachRequest(types.RelayFormatClaude, claudeAttachRequest(), set, &convmeta.Options{})
	require.NoError(t, err)
	target, ok := value.(*dto.ClaudeRequest)
	require.True(t, ok)
	require.Nil(t, target.Tools)
	require.Equal(t, []string{"unsupported_hosted_tool"}, codeList(diagnostics))
}

func TestExtractChatRequestRejectsInvalidWebSearchUserLocation(t *testing.T) {
	_, _, err := ExtractRequest(types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{
		Model:    "claude-sonnet-4-5",
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
		WebSearchOptions: &dto.WebSearchOptions{
			UserLocation: json.RawMessage(`"Shenzhen"`),
		},
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "invalid web_search_options.user_location")
}

func TestExtractChatRequestMapsToolChoiceToClaude(t *testing.T) {
	cases := []struct {
		name       string
		toolChoice any
		parallel   *bool
		wantChoice map[string]any
	}{
		{"auto", "auto", nil, map[string]any{"type": "auto"}},
		{"required", "required", nil, map[string]any{"type": "any"}},
		{"none", "none", nil, map[string]any{"type": "none"}},
		{
			"named function",
			map[string]any{"type": "function", "function": map[string]any{"name": "lookup"}},
			nil,
			map[string]any{"type": "tool", "name": "lookup"},
		},
		{
			"大小写与空白变体按上游宽松解析",
			" ReQuIrEd ",
			nil,
			map[string]any{"type": "any"},
		},
		{"any 作为 required 别名", "any", nil, map[string]any{"type": "any"}},
		{
			"parallel_tool_calls=false 叠加 disable_parallel_tool_use",
			"auto",
			kitutil.GetPointer(false),
			map[string]any{"type": "auto", "disable_parallel_tool_use": true},
		},
		{
			"tool_choice none 不再叠加并行开关",
			"none",
			kitutil.GetPointer(false),
			map[string]any{"type": "none"},
		},
		{
			"仅 parallel_tool_calls 时按 auto 处理",
			nil,
			kitutil.GetPointer(false),
			map[string]any{"type": "auto", "disable_parallel_tool_use": true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := &dto.GeneralOpenAIRequest{
				Model:    "claude-sonnet-4-5",
				Messages: []dto.Message{{Role: "user", Content: "hi"}},
				Tools: []dto.ToolCallRequest{{
					Type:     "function",
					Function: dto.FunctionRequest{Name: "lookup", Parameters: json.RawMessage(`{"type":"object"}`)},
				}},
				ParallelTooCalls: tc.parallel,
			}
			if tc.toolChoice != nil {
				request.ToolChoice = tc.toolChoice
			}
			_, set, err := ExtractRequest(types.RelayFormatOpenAI, request)
			require.NoError(t, err)
			value, diagnostics, err := AttachRequest(types.RelayFormatClaude, claudeAttachRequest(), set, &convmeta.Options{})
			require.NoError(t, err)
			require.Empty(t, diagnostics)
			target, ok := value.(*dto.ClaudeRequest)
			require.True(t, ok)
			require.Equal(t, tc.wantChoice, target.ToolChoice)
		})
	}
}

func TestExtractChatRequestRejectsToolChoiceWithoutFunctionType(t *testing.T) {
	// The host baseline accepted {"function":{"name":...}} without "type"; the
	// pipeline now fails closed (P-4.32): an unrepresentable choice is an error.
	_, set, err := ExtractRequest(types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{
		Model:      "claude-sonnet-4-5",
		Messages:   []dto.Message{{Role: "user", Content: "hi"}},
		ToolChoice: map[string]any{"function": map[string]any{"name": "lookup"}},
	})
	require.NoError(t, err)
	_, _, err = AttachRequest(types.RelayFormatClaude, claudeAttachRequest(), set, &convmeta.Options{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "is not supported by Claude")
}

func TestAttachClaudeRequestRewritesChatPseudoHostedTools(t *testing.T) {
	// Adopted upstream behaviour: Chat function tools named googleSearch,
	// codeExecution or urlContext are recognised as hosted tools for every
	// target. Under Claude, googleSearch silently becomes web_search; the other
	// two keep a loss diagnostic and are dropped under the default Allow policy.
	_, set, err := ExtractRequest(types.RelayFormatOpenAI, &dto.GeneralOpenAIRequest{
		Model:    "claude-sonnet-4-5",
		Messages: []dto.Message{{Role: "user", Content: "hi"}},
		Tools: []dto.ToolCallRequest{
			{Type: "function", Function: dto.FunctionRequest{Name: "googleSearch"}},
			{Type: "function", Function: dto.FunctionRequest{Name: "codeExecution"}},
			{Type: "function", Function: dto.FunctionRequest{Name: "urlContext"}},
		},
	})
	require.NoError(t, err)
	value, diagnostics, err := AttachRequest(types.RelayFormatClaude, claudeAttachRequest(), set, &convmeta.Options{})
	require.NoError(t, err)
	target, ok := value.(*dto.ClaudeRequest)
	require.True(t, ok)
	tools, ok := target.Tools.([]any)
	require.True(t, ok)
	require.Len(t, tools, 1)
	webSearch, ok := tools[0].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "web_search_20250305", webSearch["type"])
	require.Equal(t, "web_search", webSearch["name"])
	require.Equal(t, []string{"unsupported_hosted_tool", "unsupported_hosted_tool"}, codeList(diagnostics))
}
