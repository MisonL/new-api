package oaichat

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestOpenAIChatRequestToClaudeMessagesNormalizesToolInputSchema pins the
// host-aligned schema semantics: a missing type is injected as "object" with
// the client's property order preserved; a present type must be the string
// "object"; anything else fails instead of being silently degraded.
func TestOpenAIChatRequestToClaudeMessagesNormalizesToolInputSchema(t *testing.T) {
	tests := []struct {
		name       string
		parameters any
		wantSchema map[string]any
	}{
		{
			name:       "omitted parameters",
			parameters: nil,
			wantSchema: map[string]any{
				"type": "object",
			},
		},
		{
			name: "missing type and properties",
			parameters: map[string]any{
				"additionalProperties": false,
			},
			wantSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			maxTokens := uint(1024)
			got, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, dto.GeneralOpenAIRequest{
				Model:     "claude-test",
				MaxTokens: &maxTokens,
				Messages: []dto.Message{
					{Role: "user", Content: "Call the tool."},
				},
				Tools: []dto.ToolCallRequest{
					{
						Type: "function",
						Function: dto.FunctionRequest{
							Name:        "get_current_time",
							Description: "Get the current time",
							Parameters:  tt.parameters,
						},
					},
				},
			})

			require.NoError(t, err)
			tools, ok := got.Tools.([]any)
			require.True(t, ok)
			require.Len(t, tools, 1)
			tool, ok := tools[0].(*dto.Tool)
			require.True(t, ok)
			assert.Equal(t, "get_current_time", tool.Name)
			decoder := json.NewDecoder(bytes.NewReader(tool.InputSchema))
			decoder.UseNumber()
			var gotSchema map[string]any
			require.NoError(t, decoder.Decode(&gotSchema))
			normalizeJSONNumbers(gotSchema)
			assert.Equal(t, tt.wantSchema, gotSchema)
		})
	}
}

// TestOpenAIChatRequestToClaudeMessagesRejectsInvalidToolInputSchema pins the
// fail-closed behaviour the host requires: invalid schemas are conversion
// errors, not silently degraded requests.
func TestOpenAIChatRequestToClaudeMessagesRejectsInvalidToolInputSchema(t *testing.T) {
	tests := []struct {
		name       string
		parameters any
		wantError  string
	}{
		{
			name:       "non-object parameters",
			parameters: []any{"not", "an", "object"},
			wantError:  "must be a JSON object",
		},
		{
			name: "non-string type",
			parameters: map[string]any{
				"type":       123,
				"properties": map[string]any{},
			},
			wantError: "parameters.type must be a string",
		},
		{
			name: "wrong string type",
			parameters: map[string]any{
				"type": "string",
			},
			wantError: `parameters.type must be "object"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			maxTokens := uint(1024)
			_, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, dto.GeneralOpenAIRequest{
				Model:     "claude-test",
				MaxTokens: &maxTokens,
				Messages: []dto.Message{
					{Role: "user", Content: "Call the tool."},
				},
				Tools: []dto.ToolCallRequest{
					{
						Type: "function",
						Function: dto.FunctionRequest{
							Name:       "get_current_time",
							Parameters: tt.parameters,
						},
					},
				},
			})
			require.Error(t, err)
			require.Contains(t, err.Error(), tt.wantError)
			require.Contains(t, err.Error(), "get_current_time")
		})
	}
}

// TestOpenAIChatRequestToClaudeMessagesPreservesSchemaPropertyOrder pins the
// order-preserving behaviour: injecting a missing type must not re-encode the
// document through a map, so the client's property order survives byte for
// byte.
func TestOpenAIChatRequestToClaudeMessagesPreservesSchemaPropertyOrder(t *testing.T) {
	maxTokens := uint(1024)
	rawSchema := json.RawMessage(`{"properties":{"beta":{"type":"string"},"alpha":{"type":"string"}},"required":["beta","alpha"]}`)
	got, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, dto.GeneralOpenAIRequest{
		Model:     "claude-test",
		MaxTokens: &maxTokens,
		Messages: []dto.Message{
			{Role: "user", Content: "Call the tool."},
		},
		Tools: []dto.ToolCallRequest{
			{
				Type: "function",
				Function: dto.FunctionRequest{
					Name:       "create_record",
					Parameters: rawSchema,
				},
			},
		},
	})
	require.NoError(t, err)
	tools := got.Tools.([]any)
	tool := tools[0].(*dto.Tool)
	require.Equal(t,
		`{"type":"object","properties":{"beta":{"type":"string"},"alpha":{"type":"string"}},"required":["beta","alpha"]}`,
		string(tool.InputSchema))
}

// TestOpenAIChatRequestToClaudeMessagesRejectsDuplicateSchemaType pins the
// duplicate-key guard: a schema with two top-level type keys is ambiguous and
// must be rejected before the type-injection path can run.
func TestOpenAIChatRequestToClaudeMessagesRejectsDuplicateSchemaType(t *testing.T) {
	maxTokens := uint(1024)
	_, err := OpenAIChatRequestToClaudeMessages(context.Background(), nil, dto.GeneralOpenAIRequest{
		Model:     "claude-test",
		MaxTokens: &maxTokens,
		Messages: []dto.Message{
			{Role: "user", Content: "Call the tool."},
		},
		Tools: []dto.ToolCallRequest{
			{
				Type: "function",
				Function: dto.FunctionRequest{
					Name:       "create_record",
					Parameters: json.RawMessage(`{"type":"object","type":"object"}`),
				},
			},
		},
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "parameters.type must appear exactly once")
}

func normalizeJSONNumbers(value any) {
	switch typed := value.(type) {
	case map[string]any:
		for key, item := range typed {
			switch n := item.(type) {
			case json.Number:
				if i, err := strconv.ParseInt(n.String(), 10, 64); err == nil {
					typed[key] = int(i)
				}
			default:
				normalizeJSONNumbers(item)
			}
		}
	}
}
