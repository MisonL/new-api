package oaichat

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/require"
)

// These cases pin the host-aligned request semantics carried into this
// converter as local patches (LOCAL_PATCHES P-4.29 ... P-4.33): every rule is
// fail-closed or capability-preserving relative to upstream.

func hostSemanticsMeta() convmeta.Meta {
	return &convmeta.Values{Options: &convmeta.Options{
		IsDeepSeekModel: func(model string) bool {
			return len(model) >= 8 && model[:8] == "deepseek"
		},
	}}
}

func hostSemanticsRequest(messages []dto.Message) dto.GeneralOpenAIRequest {
	maxTokens := uint(1024)
	return dto.GeneralOpenAIRequest{
		Model:     "claude-sonnet-4-5",
		MaxTokens: &maxTokens,
		Messages:  messages,
	}
}

func TestOpenAIChatRequestToClaudeRejectsMultipleChoices(t *testing.T) {
	request := hostSemanticsRequest([]dto.Message{{Role: "user", Content: "hi"}})
	request.N = kitutil.GetPointer(3)
	_, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, request)
	require.Error(t, err)
	require.Contains(t, err.Error(), "n>1 is not supported by the Claude Messages API")

	for _, n := range []*int{nil, kitutil.GetPointer(0), kitutil.GetPointer(1)} {
		request.N = n
		_, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, request)
		require.NoError(t, err)
	}
}

func TestOpenAIChatRequestToClaudeRejectsUnsupportedRoles(t *testing.T) {
	cases := []struct {
		name    string
		message dto.Message
		wantErr string
	}{
		{"unknown role", dto.Message{Role: "model", Content: "hi"}, "is not supported by Claude"},
		{"tool without id", dto.Message{Role: "tool", Content: "result"}, "tool message requires tool_call_id"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, hostSemanticsRequest([]dto.Message{
				{Role: "user", Content: "hi"}, tc.message,
			}))
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

// Converter-direct coverage: the Chat → Claude production pipeline extracts
// tools/tool_choice/web_search_options first, so these branches only run when a
// chain hands the fields to the converter itself. The production shape is
// pinned by the toolconv tests (claude_attach_strict_test.go,
// claude_attach_websearch_test.go) and relay/channel/claude/stage6_parity_test.go.
func TestOpenAIChatRequestToClaudeValidatesTools(t *testing.T) {
	base := hostSemanticsRequest([]dto.Message{{Role: "user", Content: "hi"}})

	request := base
	request.Tools = []dto.ToolCallRequest{{Type: "custom", Function: dto.FunctionRequest{Name: "lookup"}}}
	_, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, request)
	require.Error(t, err)
	require.Contains(t, err.Error(), "tool type")

	request = base
	request.Tools = []dto.ToolCallRequest{{Type: "function", Function: dto.FunctionRequest{Name: "  "}}}
	_, err = OpenAIChatRequestToClaudeMessages(context.Background(), nil, request)
	require.Error(t, err)
	require.Contains(t, err.Error(), "tool name is required")
}

func TestOpenAIChatRequestToClaudeRejectsMalformedStopSequence(t *testing.T) {
	request := hostSemanticsRequest([]dto.Message{{Role: "user", Content: "hi"}})
	request.Stop = []any{"END", 42}
	require.NotPanics(t, func() {
		_, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, request)
		require.Error(t, err)
		require.Contains(t, err.Error(), "stop[1] must be a string")
	})
}

func TestOpenAIChatRequestToClaudeRejectsUnknownToolChoice(t *testing.T) {
	request := hostSemanticsRequest([]dto.Message{{Role: "user", Content: "hi"}})
	request.ToolChoice = "sometimes"
	_, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, request)
	require.Error(t, err)
	require.Contains(t, err.Error(), "tool_choice")
}

func TestOpenAIChatRequestToClaudeRejectsMalformedToolArguments(t *testing.T) {
	message := dto.Message{Role: "assistant", Content: "calling"}
	message.SetToolCalls([]dto.ToolCallRequest{{
		ID:       "call_1",
		Type:     "function",
		Function: dto.FunctionRequest{Name: "lookup", Arguments: "not-json"},
	}})
	_, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, hostSemanticsRequest([]dto.Message{
		{Role: "user", Content: "check"}, message,
	}))
	require.Error(t, err)
	require.Contains(t, err.Error(), "invalid arguments")
}

func TestOpenAIChatRequestToClaudeAssistantReasoningAndEmptyToolCalls(t *testing.T) {
	reasoning := "The tool result must be passed back."
	request := hostSemanticsRequest([]dto.Message{
		{Role: "user", Content: "Read the file."},
		{Role: "assistant", Content: "Reading it now.", ReasoningContent: &reasoning},
		{Role: "assistant", Content: "Final answer."},
	})
	got, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, request)
	require.NoError(t, err)
	require.Len(t, got.Messages, 3)
	blocks, ok := got.Messages[1].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, blocks, 2)
	require.Equal(t, "thinking", blocks[0].Type)
	require.NotNil(t, blocks[0].Thinking)
	require.Equal(t, reasoning, *blocks[0].Thinking)
	require.Equal(t, "text", blocks[1].Type)
	require.Equal(t, "Reading it now.", blocks[1].GetText())
	require.Equal(t, "Final answer.", got.Messages[2].Content)

	// tool_calls: [] reads as no tool calls: plain text turns still merge.
	request = hostSemanticsRequest([]dto.Message{
		{Role: "user", Content: "Start."},
		{Role: "assistant", Content: "First.", ToolCalls: json.RawMessage(`[]`)},
		{Role: "assistant", Content: "Second."},
	})
	got, err = OpenAIChatRequestToClaudeMessages(context.Background(), nil, request)
	require.NoError(t, err)
	require.Len(t, got.Messages, 2)
	require.Equal(t, "First. Second.", got.Messages[1].Content)
}

func TestOpenAIChatRequestToClaudeDeepSeekEmptyThinking(t *testing.T) {
	message := dto.Message{Role: "assistant"}
	message.SetToolCalls([]dto.ToolCallRequest{{
		ID:       "call_bare",
		Type:     "function",
		Function: dto.FunctionRequest{Name: "get_weather", Arguments: `{"city":"Hangzhou"}`},
	}})
	request := hostSemanticsRequest([]dto.Message{
		{Role: "user", Content: "How is the weather?"}, message,
	})
	request.Model = "deepseek-v4-flash"

	got, err := OpenAIChatRequestToClaudeMessages(context.Background(), hostSemanticsMeta(), request)
	require.NoError(t, err)
	require.Len(t, got.Messages, 2)
	blocks, ok := got.Messages[1].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, blocks, 2)
	require.Equal(t, "thinking", blocks[0].Type)
	require.NotNil(t, blocks[0].Thinking)
	require.Empty(t, *blocks[0].Thinking)
	require.Equal(t, "tool_use", blocks[1].Type)

	// Non-DeepSeek models do not get the fabricated empty block.
	request.Model = "claude-sonnet-4-5"
	got, err = OpenAIChatRequestToClaudeMessages(context.Background(), hostSemanticsMeta(), request)
	require.NoError(t, err)
	blocks, ok = got.Messages[1].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, blocks, 1)
	require.Equal(t, "tool_use", blocks[0].Type)
}

func TestOpenAIChatRequestToClaudePreservesCacheControl(t *testing.T) {
	cacheControl := json.RawMessage(`{"type":"ephemeral"}`)
	request := hostSemanticsRequest([]dto.Message{
		{Role: "system", Content: []dto.MediaContent{
			{Type: "text", Text: "stable instructions", CacheControl: json.RawMessage(`{"type":"ephemeral","ttl":"1h"}`)},
		}},
		{Role: "user", Content: []dto.MediaContent{
			{Type: "text", Text: "stable prefix", CacheControl: cacheControl},
			{Type: "text", Text: "volatile suffix"},
		}},
	})
	got, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, request)
	require.NoError(t, err)
	systemBlocks, ok := got.System.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, systemBlocks, 1)
	require.JSONEq(t, `{"type":"ephemeral","ttl":"1h"}`, string(systemBlocks[0].CacheControl))
	blocks, ok := got.Messages[0].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, blocks, 2)
	require.JSONEq(t, `{"type":"ephemeral"}`, string(blocks[0].CacheControl))
	require.Empty(t, blocks[1].CacheControl)
}

func TestOpenAIChatRequestToClaudeResponseFormat(t *testing.T) {
	cases := []struct {
		name       string
		format     *dto.ResponseFormat
		wantEffort string
		wantSchema string
		wantErr    string
	}{
		{
			name:       "json_schema unwraps envelope",
			format:     &dto.ResponseFormat{Type: "json_schema", JsonSchema: json.RawMessage(`{"name":"contact","strict":true,"schema":{"type":"object","properties":{"name":{"type":"string"}},"required":["name"]}}`)},
			wantSchema: `{"type":"object","properties":{"name":{"type":"string"}},"required":["name"]}`,
		},
		{
			name:       "json_object maps to open object",
			format:     &dto.ResponseFormat{Type: "json_object"},
			wantSchema: `{"type":"object"}`,
		},
		{
			name:   "text leaves output_config unset",
			format: &dto.ResponseFormat{Type: "text"},
		},
		{
			name:       "schema merges with reasoning effort",
			format:     &dto.ResponseFormat{Type: "json_schema", JsonSchema: json.RawMessage(`{"name":"c","schema":{"type":"object","properties":{"a":{"type":"string"}}}}`)},
			wantEffort: "high",
			wantSchema: `{"type":"object","properties":{"a":{"type":"string"}}}`,
		},
		{
			name:    "broken schema is rejected",
			format:  &dto.ResponseFormat{Type: "json_schema", JsonSchema: json.RawMessage(`{"name":"c","schema":"not-an-object"}`)},
			wantErr: "response_format",
		},
		{
			name:    "unknown format type is rejected",
			format:  &dto.ResponseFormat{Type: "xml"},
			wantErr: "response_format",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := hostSemanticsRequest([]dto.Message{{Role: "user", Content: "hi"}})
			request.ResponseFormat = tc.format
			if tc.wantEffort != "" {
				// Model-name suffixes are parsed by the host entry layer
				// (info.ReasoningConversion); the converter reads explicit
				// reasoning_effort directly.
				request.Model = "claude-opus-4-6"
				request.ReasoningEffort = tc.wantEffort
			}
			got, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, request)
			if tc.wantErr != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			cfg := map[string]any{}
			if len(got.OutputConfig) > 0 {
				require.NoError(t, kitutil.Unmarshal(got.OutputConfig, &cfg))
			}
			if tc.wantSchema == "" {
				require.Empty(t, got.OutputConfig)
				return
			}
			if tc.wantEffort != "" {
				require.Equal(t, tc.wantEffort, cfg["effort"])
			}
			format, ok := cfg["format"].(map[string]any)
			require.True(t, ok, "output_config.format must exist, got %v", cfg)
			require.Equal(t, "json_schema", format["type"])
			encoded, err := kitutil.Marshal(format["schema"])
			require.NoError(t, err)
			require.JSONEq(t, tc.wantSchema, string(encoded))
		})
	}
}

// Converter-direct coverage; the production attach-side mapping is P-4.39
// (toolconv attachClaudeRequest) and is covered in claude_attach_websearch_test.go.
func TestOpenAIChatRequestToClaudeMapsWebSearchOptions(t *testing.T) {
	request := hostSemanticsRequest([]dto.Message{{Role: "user", Content: "hi"}})
	request.WebSearchOptions = &dto.WebSearchOptions{
		SearchContextSize: "high",
		UserLocation:      json.RawMessage(`{"approximate":{"city":"Hangzhou","country":"CN"}}`),
	}
	got, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, request)
	require.NoError(t, err)
	tools, ok := got.Tools.([]any)
	require.True(t, ok)
	require.Len(t, tools, 1)
	webSearch, ok := tools[0].(*dto.ClaudeWebSearchTool)
	require.True(t, ok)
	require.Equal(t, "web_search_20250305", webSearch.Type)
	require.Equal(t, 10, webSearch.MaxUses)
	require.NotNil(t, webSearch.UserLocation)
	require.Equal(t, "Hangzhou", webSearch.UserLocation.City)
}
