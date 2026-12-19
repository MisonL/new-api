package claude

import (
	"encoding/base64"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestFormatClaudeResponseInfo_MessageStart(t *testing.T) {
	claudeInfo := &ClaudeResponseInfo{
		Usage: &dto.Usage{},
	}
	claudeResponse := &dto.ClaudeResponse{
		Type: "message_start",
		Message: &dto.ClaudeMediaMessage{
			Id:    "msg_123",
			Model: "claude-3-5-sonnet",
			Usage: &dto.ClaudeUsage{
				InputTokens:              100,
				OutputTokens:             1,
				CacheCreationInputTokens: 50,
				CacheReadInputTokens:     30,
			},
		},
	}

	ok := FormatClaudeResponseInfo(claudeResponse, nil, claudeInfo)
	if !ok {
		t.Fatal("expected true")
	}
	if claudeInfo.Usage.PromptTokens != 100 {
		t.Errorf("PromptTokens = %d, want 100", claudeInfo.Usage.PromptTokens)
	}
	if claudeInfo.Usage.PromptTokensDetails.CachedTokens != 30 {
		t.Errorf("CachedTokens = %d, want 30", claudeInfo.Usage.PromptTokensDetails.CachedTokens)
	}
	if claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens != 50 {
		t.Errorf("CachedCreationTokens = %d, want 50", claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens)
	}
	if claudeInfo.ResponseId != "msg_123" {
		t.Errorf("ResponseId = %s, want msg_123", claudeInfo.ResponseId)
	}
	if claudeInfo.Model != "claude-3-5-sonnet" {
		t.Errorf("Model = %s, want claude-3-5-sonnet", claudeInfo.Model)
	}
}

func TestFormatClaudeResponseInfo_MessageDelta_FullUsage(t *testing.T) {
	// message_start 先积累 usage
	claudeInfo := &ClaudeResponseInfo{
		Usage: &dto.Usage{
			PromptTokens: 100,
			PromptTokensDetails: dto.InputTokenDetails{
				CachedTokens:         30,
				CachedCreationTokens: 50,
			},
			CompletionTokens: 1,
		},
	}

	// message_delta 带完整 usage（原生 Anthropic 场景）
	claudeResponse := &dto.ClaudeResponse{
		Type: "message_delta",
		Usage: &dto.ClaudeUsage{
			InputTokens:              100,
			OutputTokens:             200,
			CacheCreationInputTokens: 50,
			CacheReadInputTokens:     30,
		},
	}

	ok := FormatClaudeResponseInfo(claudeResponse, nil, claudeInfo)
	if !ok {
		t.Fatal("expected true")
	}
	if claudeInfo.Usage.PromptTokens != 100 {
		t.Errorf("PromptTokens = %d, want 100", claudeInfo.Usage.PromptTokens)
	}
	if claudeInfo.Usage.CompletionTokens != 200 {
		t.Errorf("CompletionTokens = %d, want 200", claudeInfo.Usage.CompletionTokens)
	}
	if claudeInfo.Usage.TotalTokens != 300 {
		t.Errorf("TotalTokens = %d, want 300", claudeInfo.Usage.TotalTokens)
	}
	if !claudeInfo.Done {
		t.Error("expected Done = true")
	}
}

func TestFormatClaudeResponseInfo_MessageDelta_OnlyOutputTokens(t *testing.T) {
	// 模拟 Bedrock: message_start 已积累 usage
	claudeInfo := &ClaudeResponseInfo{
		Usage: &dto.Usage{
			PromptTokens: 100,
			PromptTokensDetails: dto.InputTokenDetails{
				CachedTokens:         30,
				CachedCreationTokens: 50,
			},
			CompletionTokens:            1,
			ClaudeCacheCreation5mTokens: 10,
			ClaudeCacheCreation1hTokens: 20,
		},
	}

	// Bedrock 的 message_delta 只有 output_tokens，缺少 input_tokens 和 cache 字段
	claudeResponse := &dto.ClaudeResponse{
		Type: "message_delta",
		Usage: &dto.ClaudeUsage{
			OutputTokens: 200,
			// InputTokens, CacheCreationInputTokens, CacheReadInputTokens 都是 0
		},
	}

	ok := FormatClaudeResponseInfo(claudeResponse, nil, claudeInfo)
	if !ok {
		t.Fatal("expected true")
	}
	// PromptTokens 应保持 message_start 的值（因为 message_delta 的 InputTokens=0，不更新）
	if claudeInfo.Usage.PromptTokens != 100 {
		t.Errorf("PromptTokens = %d, want 100", claudeInfo.Usage.PromptTokens)
	}
	if claudeInfo.Usage.CompletionTokens != 200 {
		t.Errorf("CompletionTokens = %d, want 200", claudeInfo.Usage.CompletionTokens)
	}
	if claudeInfo.Usage.TotalTokens != 300 {
		t.Errorf("TotalTokens = %d, want 300", claudeInfo.Usage.TotalTokens)
	}
	// cache 字段应保持 message_start 的值
	if claudeInfo.Usage.PromptTokensDetails.CachedTokens != 30 {
		t.Errorf("CachedTokens = %d, want 30", claudeInfo.Usage.PromptTokensDetails.CachedTokens)
	}
	if claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens != 50 {
		t.Errorf("CachedCreationTokens = %d, want 50", claudeInfo.Usage.PromptTokensDetails.CachedCreationTokens)
	}
	if claudeInfo.Usage.ClaudeCacheCreation5mTokens != 10 {
		t.Errorf("ClaudeCacheCreation5mTokens = %d, want 10", claudeInfo.Usage.ClaudeCacheCreation5mTokens)
	}
	if claudeInfo.Usage.ClaudeCacheCreation1hTokens != 20 {
		t.Errorf("ClaudeCacheCreation1hTokens = %d, want 20", claudeInfo.Usage.ClaudeCacheCreation1hTokens)
	}
	if !claudeInfo.Done {
		t.Error("expected Done = true")
	}
}

func TestFormatClaudeResponseInfo_NilClaudeInfo(t *testing.T) {
	claudeResponse := &dto.ClaudeResponse{Type: "message_start"}
	ok := FormatClaudeResponseInfo(claudeResponse, nil, nil)
	if ok {
		t.Error("expected false for nil claudeInfo")
	}
}

func TestFormatClaudeResponseInfo_ContentBlockDelta(t *testing.T) {
	text := "hello"
	claudeInfo := &ClaudeResponseInfo{
		Usage:        &dto.Usage{},
		ResponseText: strings.Builder{},
	}
	claudeResponse := &dto.ClaudeResponse{
		Type: "content_block_delta",
		Delta: &dto.ClaudeMediaMessage{
			Text: &text,
		},
	}

	ok := FormatClaudeResponseInfo(claudeResponse, nil, claudeInfo)
	if !ok {
		t.Fatal("expected true")
	}
	if claudeInfo.ResponseText.String() != "hello" {
		t.Errorf("ResponseText = %q, want %q", claudeInfo.ResponseText.String(), "hello")
	}
}

func TestBuildOpenAIStyleUsageFromClaudeUsage(t *testing.T) {
	usage := &dto.Usage{
		PromptTokens:     100,
		CompletionTokens: 20,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         30,
			CachedCreationTokens: 50,
		},
		ClaudeCacheCreation5mTokens: 10,
		ClaudeCacheCreation1hTokens: 20,
		UsageSemantic:               "anthropic",
	}

	openAIUsage := buildOpenAIStyleUsageFromClaudeUsage(usage)

	if openAIUsage.PromptTokens != 180 {
		t.Fatalf("PromptTokens = %d, want 180", openAIUsage.PromptTokens)
	}
	if openAIUsage.InputTokens != 180 {
		t.Fatalf("InputTokens = %d, want 180", openAIUsage.InputTokens)
	}
	if openAIUsage.TotalTokens != 200 {
		t.Fatalf("TotalTokens = %d, want 200", openAIUsage.TotalTokens)
	}
	if openAIUsage.UsageSemantic != "openai" {
		t.Fatalf("UsageSemantic = %s, want openai", openAIUsage.UsageSemantic)
	}
	if openAIUsage.UsageSource != "anthropic" {
		t.Fatalf("UsageSource = %s, want anthropic", openAIUsage.UsageSource)
	}
}

func TestBuildOpenAIStyleUsageFromClaudeUsagePreservesCacheCreationRemainder(t *testing.T) {
	tests := []struct {
		name                    string
		cachedCreationTokens    int
		cacheCreationTokens5m   int
		cacheCreationTokens1h   int
		expectedTotalInputToken int
	}{
		{
			name:                    "prefers aggregate when it includes remainder",
			cachedCreationTokens:    50,
			cacheCreationTokens5m:   10,
			cacheCreationTokens1h:   20,
			expectedTotalInputToken: 180,
		},
		{
			name:                    "falls back to split tokens when aggregate missing",
			cachedCreationTokens:    0,
			cacheCreationTokens5m:   10,
			cacheCreationTokens1h:   20,
			expectedTotalInputToken: 160,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			usage := &dto.Usage{
				PromptTokens:     100,
				CompletionTokens: 20,
				PromptTokensDetails: dto.InputTokenDetails{
					CachedTokens:         30,
					CachedCreationTokens: tt.cachedCreationTokens,
				},
				ClaudeCacheCreation5mTokens: tt.cacheCreationTokens5m,
				ClaudeCacheCreation1hTokens: tt.cacheCreationTokens1h,
				UsageSemantic:               "anthropic",
			}

			openAIUsage := buildOpenAIStyleUsageFromClaudeUsage(usage)

			if openAIUsage.PromptTokens != tt.expectedTotalInputToken {
				t.Fatalf("PromptTokens = %d, want %d", openAIUsage.PromptTokens, tt.expectedTotalInputToken)
			}
			if openAIUsage.InputTokens != tt.expectedTotalInputToken {
				t.Fatalf("InputTokens = %d, want %d", openAIUsage.InputTokens, tt.expectedTotalInputToken)
			}
		})
	}
}

func TestBuildOpenAIStyleUsageFromClaudeUsageDefaultsAggregateCacheCreationTo5m(t *testing.T) {
	usage := &dto.Usage{
		PromptTokens:     100,
		CompletionTokens: 20,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         30,
			CachedCreationTokens: 50,
		},
		UsageSemantic: "anthropic",
	}

	openAIUsage := buildOpenAIStyleUsageFromClaudeUsage(usage)

	require.Equal(t, 50, openAIUsage.ClaudeCacheCreation5mTokens)
	require.Equal(t, 0, openAIUsage.ClaudeCacheCreation1hTokens)
}

func TestConvertOpenAIRequestToClaude_RejectsUnknownFileContent(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model: "claude-3-5-sonnet",
		Messages: []dto.Message{
			{
				Role: "user",
				Content: []any{
					dto.MediaContent{
						Type: dto.ContentTypeText,
						Text: "see attachment",
					},
					dto.MediaContent{
						Type: dto.ContentTypeFile,
						File: &dto.MessageFile{
							FileName: "blob.bin",
							FileData: "AA==",
						},
					},
				},
			},
		},
	}

	_, err := convertOpenAIRequestToClaude(nil, request)
	require.Error(t, err)
	require.ErrorContains(t, err, "cannot determine MIME type")
}

func TestConvertOpenAIRequestToClaudeUsesExplicitFileMimeType(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model: "claude-3-5-sonnet",
		Messages: []dto.Message{{
			Role: "user",
			Content: []any{dto.MediaContent{
				Type: dto.ContentTypeFile,
				File: &dto.MessageFile{
					FileName: "opaque.bin",
					FileData: "JVBERi0xLjQK",
					MimeType: "application/pdf",
				},
			}},
		}},
	}

	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	content, ok := claudeRequest.Messages[0].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, content, 1)
	require.Equal(t, "document", content[0].Type)
}

func TestConvertOpenAIRequestToClaude_PreservesAssistantReasoningContentWithToolCalls(t *testing.T) {
	reasoning := "Need to call a tool before answering."
	message := dto.Message{
		Role:             "assistant",
		ReasoningContent: &reasoning,
	}
	message.SetToolCalls([]dto.ToolCallRequest{
		{
			ID:   "call_1",
			Type: "function",
			Function: dto.FunctionRequest{
				Name:      "get_weather",
				Arguments: `{"city":"Hangzhou"}`,
			},
		},
	})
	request := dto.GeneralOpenAIRequest{
		Model: "deepseek-v4-flash",
		Messages: []dto.Message{
			{
				Role:    "user",
				Content: "How is the weather?",
			},
			message,
		},
	}

	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	require.Len(t, claudeRequest.Messages, 2)

	content, ok := claudeRequest.Messages[1].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, content, 2)
	require.Equal(t, "thinking", content[0].Type)
	require.NotNil(t, content[0].Thinking)
	require.Equal(t, reasoning, *content[0].Thinking)
	require.Equal(t, "tool_use", content[1].Type)
	require.Equal(t, "call_1", content[1].Id)
	require.Equal(t, "get_weather", content[1].Name)
	require.Equal(t, map[string]any{"city": "Hangzhou"}, content[1].Input)
}

func TestConvertOpenAIRequestToClaude_TreatsEmptyToolCallsAsNoToolCalls(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model: "deepseek-v4-flash",
		Messages: []dto.Message{
			{
				Role:    "user",
				Content: "Start.",
			},
			{
				Role:      "assistant",
				Content:   "First.",
				ToolCalls: []byte(`[]`),
			},
			{
				Role:    "assistant",
				Content: "Second.",
			},
		},
	}

	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	require.Len(t, claudeRequest.Messages, 2)
	require.Equal(t, "assistant", claudeRequest.Messages[1].Role)
	require.Equal(t, "First. Second.", claudeRequest.Messages[1].Content)
}

func TestConvertOpenAIRequestToClaude_DoesNotMergeAssistantReasoningWithAdjacentText(t *testing.T) {
	reasoning := "The tool result must be passed back."
	request := dto.GeneralOpenAIRequest{
		Model: "deepseek-v4-flash",
		Messages: []dto.Message{
			{
				Role:    "user",
				Content: "Read the file.",
			},
			{
				Role:             "assistant",
				Content:          "Reading it now.",
				ReasoningContent: &reasoning,
			},
			{
				Role:    "assistant",
				Content: "Final answer.",
			},
		},
	}

	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	require.Len(t, claudeRequest.Messages, 3)

	reasoningContent, ok := claudeRequest.Messages[1].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, reasoningContent, 2)
	require.Equal(t, "thinking", reasoningContent[0].Type)
	require.NotNil(t, reasoningContent[0].Thinking)
	require.Equal(t, reasoning, *reasoningContent[0].Thinking)
	require.Equal(t, "text", reasoningContent[1].Type)
	require.NotNil(t, reasoningContent[1].Text)
	require.Equal(t, "Reading it now.", *reasoningContent[1].Text)
	require.Equal(t, "Final answer.", claudeRequest.Messages[2].Content)
}

// OpenAI 协议不承载 thinking 签名：经 OpenAI 协议往返的历史只能还原推理
// 文本，无法还原 signature。该用例固化"转换不得伪造签名"这一约束；真实
// Anthropic 上游是否接受无签名块尚无实测（见 docs/reviews/
// CR-CHANNEL-THINKING-SIGNATURE-ROUNDTRIP-2026-11-26.md）。若上游强制
// 签名，请求会在上游被拒，不会被网关静默当成成功。
func TestConvertOpenAIRequestToClaude_DoesNotFabricateThinkingSignature(t *testing.T) {
	reasoning := "the signature was dropped by the OpenAI hop"
	request := dto.GeneralOpenAIRequest{
		Model: "claude-sonnet-4-5-20250929",
		Messages: []dto.Message{
			{Role: "user", Content: "run it"},
			{
				Role:             "assistant",
				Content:          "running",
				ReasoningContent: &reasoning,
			},
		},
	}

	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	require.Len(t, claudeRequest.Messages, 2)

	content, ok := claudeRequest.Messages[1].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, content, 2)
	require.Equal(t, "thinking", content[0].Type)
	require.NotNil(t, content[0].Thinking)
	require.Equal(t, reasoning, *content[0].Thinking)
	require.Empty(t, content[0].Signature, "OpenAI reasoning_content carries no signature; the converter must not fabricate one")
}

func TestResponseClaude2OpenAI_PreservesThinkingAndToolUse(t *testing.T) {
	thinking := "Need to call a tool before answering."
	text := "Let me check that."
	claudeResponse := &dto.ClaudeResponse{
		Id:         "msg_test",
		Model:      "mimo-v2.5-pro",
		StopReason: "tool_use",
		Content: []dto.ClaudeMediaMessage{
			{
				Type:     "thinking",
				Thinking: &thinking,
			},
			{
				Type: "text",
				Text: &text,
			},
			{
				Type: "tool_use",
				Id:   "toolu_01",
				Name: "get_weather",
				Input: map[string]any{
					"city": "Shanghai",
				},
			},
		},
	}

	openAIResponse := ResponseClaude2OpenAI(claudeResponse)
	require.Len(t, openAIResponse.Choices, 1)

	choice := openAIResponse.Choices[0]
	require.Equal(t, "assistant", choice.Message.Role)
	require.Equal(t, "tool_calls", choice.FinishReason)
	require.Equal(t, text, choice.Message.StringContent())
	require.Equal(t, thinking, choice.Message.GetReasoningContent())

	toolCalls := choice.Message.ParseToolCalls()
	require.Len(t, toolCalls, 1)
	require.Equal(t, "toolu_01", toolCalls[0].ID)
	require.Equal(t, "function", toolCalls[0].Type)
	require.Equal(t, "get_weather", toolCalls[0].Function.Name)
	require.JSONEq(t, `{"city":"Shanghai"}`, toolCalls[0].Function.Arguments)
}

func TestResponseClaude2OpenAI_ConcatenatesMultipleThinkingBlocks(t *testing.T) {
	firstThinking := "first step"
	secondThinking := "second step"
	firstText := "alpha"
	secondText := " beta"
	claudeResponse := &dto.ClaudeResponse{
		Id:         "msg_test",
		Model:      "deepseek-v4-pro",
		StopReason: "end_turn",
		Content: []dto.ClaudeMediaMessage{
			{
				Type:     "thinking",
				Thinking: &firstThinking,
			},
			{
				Type: "text",
				Text: &firstText,
			},
			{
				Type:     "thinking",
				Thinking: &secondThinking,
			},
			{
				Type: "text",
				Text: &secondText,
			},
		},
	}

	openAIResponse := ResponseClaude2OpenAI(claudeResponse)
	require.Len(t, openAIResponse.Choices, 1)
	require.Equal(t, "alpha beta", openAIResponse.Choices[0].Message.StringContent())
	require.Equal(t, "first step\nsecond step", openAIResponse.Choices[0].Message.GetReasoningContent())
}

func TestConvertOpenAIRequestToClaude_SupportsPDFFileContent(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model: "claude-3-5-sonnet",
		Messages: []dto.Message{
			{
				Role: "user",
				Content: []any{
					dto.MediaContent{
						Type: dto.ContentTypeFile,
						File: &dto.MessageFile{
							FileName: "spec.pdf",
							FileData: "JVBERi0xLjQK",
						},
					},
					dto.MediaContent{
						Type: dto.ContentTypeText,
						Text: "summarize it",
					},
				},
			},
		},
	}

	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	require.Len(t, claudeRequest.Messages, 1)

	content, ok := claudeRequest.Messages[0].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, content, 2)
	require.Equal(t, "document", content[0].Type)
	require.NotNil(t, content[0].Source)
	require.Equal(t, "base64", content[0].Source.Type)
	require.Equal(t, "application/pdf", content[0].Source.MediaType)
	require.Equal(t, "JVBERi0xLjQK", content[0].Source.Data)
	require.Equal(t, "text", content[1].Type)
	require.NotNil(t, content[1].Text)
	require.Equal(t, "summarize it", *content[1].Text)
}

func TestConvertOpenAIRequestToClaude_ConvertsTextFileContentToText(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model: "claude-3-5-sonnet",
		Messages: []dto.Message{
			{
				Role: "user",
				Content: []any{
					dto.MediaContent{
						Type: dto.ContentTypeFile,
						File: &dto.MessageFile{
							FileName: "notes.txt",
							FileData: base64.StdEncoding.EncodeToString([]byte("alpha\nbeta")),
						},
					},
				},
			},
		},
	}

	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	require.Len(t, claudeRequest.Messages, 1)

	content, ok := claudeRequest.Messages[0].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, content, 1)
	require.Equal(t, "text", content[0].Type)
	require.NotNil(t, content[0].Text)
	require.Equal(t, "alpha\nbeta", *content[0].Text)
}

func TestConvertOpenAIRequestToClaudePreservesRawToolSchema(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model: "claude-3-5-sonnet",
		Tools: []dto.ToolCallRequest{{
			Type: "function",
			Function: dto.FunctionRequest{
				Name:       "lookup",
				Parameters: common.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}},"additionalProperties":false}`),
			},
		}},
		Messages: []dto.Message{{Role: "user", Content: "check"}},
	}

	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	tools, err := common.Any2Type[[]dto.Tool](claudeRequest.Tools)
	require.NoError(t, err)
	require.Len(t, tools, 1)
	var schemaFields struct {
		Type                 string `json:"type"`
		AdditionalProperties bool   `json:"additionalProperties"`
	}
	require.NoError(t, common.Unmarshal(tools[0].InputSchema, &schemaFields))
	require.Equal(t, "object", schemaFields.Type)
	require.False(t, schemaFields.AdditionalProperties)
}

func TestConvertOpenAIRequestToClaudeMapsDeveloperMessagesToSystem(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model: "claude-3-5-sonnet",
		Messages: []dto.Message{
			{Role: "developer", Content: "Follow the policy."},
			{Role: "user", Content: "Hello"},
		},
	}

	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	require.Len(t, claudeRequest.Messages, 1)
	require.Equal(t, "Hello", claudeRequest.Messages[0].Content)
	system, ok := claudeRequest.System.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, system, 1)
	require.Equal(t, "Follow the policy.", system[0].GetText())
}

func TestConvertOpenAIRequestToClaudeRejectsMalformedStopSequence(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model: "claude-3-5-sonnet",
		Stop:  []interface{}{"END", 42},
		Messages: []dto.Message{{
			Role:    "user",
			Content: "Hello",
		}},
	}

	require.NotPanics(t, func() {
		_, err := convertOpenAIRequestToClaude(nil, request)
		require.Error(t, err)
	})
}

func TestConvertOpenAIRequestToClaudeRejectsMalformedToolArguments(t *testing.T) {
	message := dto.Message{Role: "assistant", Content: "calling"}
	message.SetToolCalls([]dto.ToolCallRequest{{
		ID:   "call_1",
		Type: "function",
		Function: dto.FunctionRequest{
			Name:      "lookup",
			Arguments: "not-json",
		},
	}})

	request := dto.GeneralOpenAIRequest{
		Model:    "claude-3-5-sonnet",
		Messages: []dto.Message{{Role: "user", Content: "check"}, message},
	}

	_, err := convertOpenAIRequestToClaude(nil, request)
	require.Error(t, err)
	require.Contains(t, err.Error(), "invalid arguments")
}

func TestConvertOpenAIRequestToClaudeRejectsUnknownToolChoice(t *testing.T) {
	_, err := convertOpenAIRequestToClaude(nil, dto.GeneralOpenAIRequest{
		Model:      "claude-3-5-sonnet",
		ToolChoice: "sometimes",
		Messages:   []dto.Message{{Role: "user", Content: "check"}},
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "tool_choice")
}

func TestStreamResponseClaude2OpenAIIgnoresOpaqueSignatureDelta(t *testing.T) {
	response := StreamResponseClaude2OpenAI(&dto.ClaudeResponse{
		Type: "content_block_delta",
		Delta: &dto.ClaudeMediaMessage{
			Type:      "signature_delta",
			Signature: "opaque-signature",
		},
	})

	require.Nil(t, response)
}

func TestStreamResponseClaude2OpenAIRejectsUnknownEvent(t *testing.T) {
	// 9.2.1 第 1 条裁定=保留本地严格性：未知事件 type 由宿主前置校验报错，
	// relaykit 的 ConvertChunk 会静默丢弃。
	err := validateClaudeStreamEventForOpenAI(&dto.ClaudeResponse{Type: "future_event"})

	require.Error(t, err)
	require.Contains(t, err.Error(), "future_event")
}

func TestClaudeStreamEventValidatorCoversBatch3Strictness(t *testing.T) {
	// 9.2.1 第 2/3/5/6/7/8 条裁定=保留本地严格性：逐条对迁移前本地流式
	// 转换器的报错分支钉一条。
	invalid := []struct {
		name     string
		response *dto.ClaudeResponse
		want     string
	}{
		{
			"unknown content block type",
			&dto.ClaudeResponse{Type: "content_block_start", ContentBlock: &dto.ClaudeMediaMessage{Type: "future_block"}},
			"future_block",
		},
		{
			"missing content_block",
			&dto.ClaudeResponse{Type: "content_block_start"},
			"missing content_block",
		},
		{
			"redacted_thinking block",
			&dto.ClaudeResponse{Type: "content_block_start", ContentBlock: &dto.ClaudeMediaMessage{Type: "redacted_thinking"}},
			"redacted_thinking",
		},
		{
			"missing delta",
			&dto.ClaudeResponse{Type: "content_block_delta"},
			"missing delta",
		},
		{
			"unknown delta type",
			&dto.ClaudeResponse{Type: "content_block_delta", Delta: &dto.ClaudeMediaMessage{Type: "future_delta"}},
			"future_delta",
		},
		{
			"text_delta missing text",
			&dto.ClaudeResponse{Type: "content_block_delta", Delta: &dto.ClaudeMediaMessage{Type: "text_delta"}},
			"missing text",
		},
		{
			"input_json_delta missing partial_json",
			&dto.ClaudeResponse{Type: "content_block_delta", Delta: &dto.ClaudeMediaMessage{Type: "input_json_delta"}},
			"missing partial_json",
		},
	}
	for _, c := range invalid {
		t.Run(c.name, func(t *testing.T) {
			err := validateClaudeStreamEventForOpenAI(c.response)
			require.Error(t, err)
			require.Contains(t, err.Error(), c.want)
		})
	}

	text := "hello"
	valid := []struct {
		name     string
		response *dto.ClaudeResponse
	}{
		{"text block", &dto.ClaudeResponse{Type: "content_block_start", ContentBlock: &dto.ClaudeMediaMessage{Type: "text"}}},
		{"thinking block", &dto.ClaudeResponse{Type: "content_block_start", ContentBlock: &dto.ClaudeMediaMessage{Type: "thinking"}}},
		{"hosted mcp_tool_use block", &dto.ClaudeResponse{Type: "content_block_start", ContentBlock: &dto.ClaudeMediaMessage{Type: "mcp_tool_use"}}},
		{"text delta", &dto.ClaudeResponse{Type: "content_block_delta", Delta: &dto.ClaudeMediaMessage{Type: "text_delta", Text: &text}}},
		{"thinking delta", &dto.ClaudeResponse{Type: "content_block_delta", Delta: &dto.ClaudeMediaMessage{Type: "thinking_delta"}}},
		{"signature delta", &dto.ClaudeResponse{Type: "content_block_delta", Delta: &dto.ClaudeMediaMessage{Type: "signature_delta"}}},
		{"citations delta", &dto.ClaudeResponse{Type: "content_block_delta", Delta: &dto.ClaudeMediaMessage{Type: "citations_delta"}}},
		{"input_json delta", &dto.ClaudeResponse{Type: "content_block_delta", Delta: &dto.ClaudeMediaMessage{Type: "input_json_delta", PartialJson: &text}}},
	}
	for _, c := range valid {
		t.Run(c.name, func(t *testing.T) {
			require.NoError(t, validateClaudeStreamEventForOpenAI(c.response))
		})
	}
}

func TestStreamResponseClaude2OpenAIRejectsIncompleteToolBlock(t *testing.T) {
	// 9.2.1 第 4 条裁定=保留本地严格性：tool_use 块缺 id/name 由宿主前置
	// 校验报错，relaykit 会产出空 id/name 的 tool_call。
	err := validateClaudeStreamEventForOpenAI(&dto.ClaudeResponse{
		Type: "content_block_start",
		ContentBlock: &dto.ClaudeMediaMessage{
			Type: "tool_use",
			Name: "lookup",
		},
	})

	require.Error(t, err)
	require.Contains(t, err.Error(), "requires id and name")
}

func TestStreamResponseClaude2OpenAIHandlesMissingPartialJSON(t *testing.T) {
	response := StreamResponseClaude2OpenAI(&dto.ClaudeResponse{
		Type: "content_block_delta",
		Delta: &dto.ClaudeMediaMessage{
			Type: "input_json_delta",
		},
	})

	require.Nil(t, response)
}

// An OpenAI-protocol client (Codex and similar) sends tool_calls without any
// reasoning field. DeepSeek's Anthropic endpoint rejects that history, so the
// conversion has to materialize the empty thinking block the upstream expects.
func TestConvertOpenAIRequestToClaude_AddsEmptyThinkingForDeepSeekToolCalls(t *testing.T) {
	message := dto.Message{Role: "assistant"}
	message.SetToolCalls([]dto.ToolCallRequest{
		{
			ID:   "call_bare",
			Type: "function",
			Function: dto.FunctionRequest{
				Name:      "get_weather",
				Arguments: `{"city":"Hangzhou"}`,
			},
		},
	})
	request := dto.GeneralOpenAIRequest{
		Model: "deepseek-v4-flash",
		Messages: []dto.Message{
			{Role: "user", Content: "How is the weather?"},
			message,
		},
	}

	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	require.Len(t, claudeRequest.Messages, 2)

	content, ok := claudeRequest.Messages[1].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, content, 2)
	require.Equal(t, "thinking", content[0].Type)
	require.NotNil(t, content[0].Thinking)
	require.Empty(t, *content[0].Thinking)
	require.Equal(t, "tool_use", content[1].Type)
	require.Equal(t, "call_bare", content[1].Id)
}

// Non-DeepSeek Anthropic models do not impose the rule.
func TestConvertOpenAIRequestToClaude_DoesNotAddThinkingForOtherModels(t *testing.T) {
	message := dto.Message{Role: "assistant"}
	message.SetToolCalls([]dto.ToolCallRequest{
		{
			ID:   "call_bare",
			Type: "function",
			Function: dto.FunctionRequest{
				Name:      "get_weather",
				Arguments: `{"city":"Hangzhou"}`,
			},
		},
	})
	request := dto.GeneralOpenAIRequest{
		Model: "claude-sonnet-4-5-20250929",
		Messages: []dto.Message{
			{Role: "user", Content: "How is the weather?"},
			message,
		},
	}

	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	require.Len(t, claudeRequest.Messages, 2)

	content, ok := claudeRequest.Messages[1].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, content, 1)
	require.Equal(t, "tool_use", content[0].Type)
}

// 输入全部命中缓存时上游回报的 PromptTokens 是显式 0（cache 在单独字段），
// 拒答等场景下输出也是显式 0。两者都不该被估算值覆盖。
func TestHandleStreamFinalResponseKeepsExplicitZeroUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("fully cached prompt keeps zero input", func(t *testing.T) {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		info := &relaycommon.RelayInfo{
			RelayFormat:             types.RelayFormatClaude,
			FinalRequestRelayFormat: types.RelayFormatClaude,
			ChannelMeta:             &relaycommon.ChannelMeta{UpstreamModelName: "claude-opus-4-8"},
		}
		info.SetEstimatePromptTokens(1234)
		claudeInfo := &ClaudeResponseInfo{
			Usage: &dto.Usage{
				PromptTokens:                0,
				CompletionTokens:            0,
				PromptTokensDetails:         dto.InputTokenDetails{CachedTokens: 5000},
				ClaudeCacheCreation5mTokens: 200,
			},
			Done: true,
		}

		HandleStreamFinalResponse(ctx, info, claudeInfo)

		require.Zero(t, claudeInfo.Usage.PromptTokens)
		require.Equal(t, 5000, claudeInfo.Usage.PromptTokensDetails.CachedTokens)
		require.Zero(t, claudeInfo.Usage.CompletionTokens)
	})

	t.Run("refusal before any output keeps zero output", func(t *testing.T) {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		info := &relaycommon.RelayInfo{
			RelayFormat:             types.RelayFormatClaude,
			FinalRequestRelayFormat: types.RelayFormatClaude,
			ChannelMeta:             &relaycommon.ChannelMeta{UpstreamModelName: "claude-opus-4-8"},
		}
		info.SetEstimatePromptTokens(1234)
		claudeInfo := &ClaudeResponseInfo{
			Usage: &dto.Usage{
				PromptTokens:     100,
				CompletionTokens: 0,
			},
			Done: true,
		}

		HandleStreamFinalResponse(ctx, info, claudeInfo)

		require.Zero(t, claudeInfo.Usage.CompletionTokens)
	})

	t.Run("missing counts are still estimated", func(t *testing.T) {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		info := &relaycommon.RelayInfo{
			RelayFormat:             types.RelayFormatClaude,
			FinalRequestRelayFormat: types.RelayFormatClaude,
			ChannelMeta:             &relaycommon.ChannelMeta{UpstreamModelName: "claude-opus-4-8"},
		}
		info.SetEstimatePromptTokens(1234)
		claudeInfo := &ClaudeResponseInfo{
			ResponseText: strings.Builder{},
			Usage:        &dto.Usage{},
			Done:         false,
		}
		claudeInfo.ResponseText.WriteString("partial answer")

		HandleStreamFinalResponse(ctx, info, claudeInfo)

		require.NotZero(t, claudeInfo.Usage.PromptTokens)
		require.NotZero(t, claudeInfo.Usage.CompletionTokens)
	})
}

// Opus 4.7 拒绝 thinking.type="enabled"。带 reasoning_effort 的请求若把它覆盖回
// enabled，上游会 400；对 4.7 必须保留 adaptive，只把 effort 映射到 output_config。
func TestConvertOpenAIRequestToClaude_Opus47ReasoningEffortStaysAdaptive(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model:           "claude-opus-4-7",
		ReasoningEffort: "high",
		Messages: []dto.Message{
			{Role: "user", Content: "hi"},
		},
	}

	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	require.NotNil(t, claudeRequest.Thinking)
	require.Equal(t, "adaptive", claudeRequest.Thinking.Type)
	require.JSONEq(t, `{"effort":"high"}`, string(claudeRequest.OutputConfig))
	require.Nil(t, claudeRequest.Temperature)
	require.Nil(t, claudeRequest.TopP)
	require.Nil(t, claudeRequest.TopK)
}

func TestConvertOpenAIRequestToClaude_Opus47ThinkingModelReasoningEffortStaysAdaptive(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model:           "claude-opus-4-7-thinking",
		ReasoningEffort: "low",
		Messages: []dto.Message{
			{Role: "user", Content: "hi"},
		},
	}

	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	require.Equal(t, "claude-opus-4-7", claudeRequest.Model)
	require.NotNil(t, claudeRequest.Thinking)
	require.Equal(t, "adaptive", claudeRequest.Thinking.Type)
	// 思考等级渲染已按设计稿 §3.1（“采用上游”）切到 relaykit 渲染器：模型名里的
	// 后缀与请求字段冲突时后缀胜出（`-thinking` 表示 high），override 会以
	// suffix_overrode_request 诊断落账，不再是静默改写。4.7 仍然只能是 adaptive。
	require.JSONEq(t, `{"effort":"high"}`, string(claudeRequest.OutputConfig))
}

// 非 4.7 模型保持 manual thinking（budget_tokens）语义；预算由 max_tokens 与
// 档位百分比推导（relaykit 渲染器），不再使用旧的 1280/2048/4096 定值。
func TestConvertOpenAIRequestToClaude_NonOpus47ReasoningEffortUsesBudget(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model:           "claude-sonnet-4-5",
		ReasoningEffort: "medium",
		MaxTokens:       common.GetPointer(uint(4096)),
		Messages: []dto.Message{
			{Role: "user", Content: "hi"},
		},
	}

	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	require.NotNil(t, claudeRequest.Thinking)
	require.Equal(t, "enabled", claudeRequest.Thinking.Type)
	require.NotNil(t, claudeRequest.Thinking.BudgetTokens)
	// medium = max_tokens 的 50%。
	require.Equal(t, 2048, *claudeRequest.Thinking.BudgetTokens)
}

// OpenRouter reasoning.max_tokens 在 4.7 上同样不能落成 enabled。
func TestConvertOpenAIRequestToClaude_Opus47ReasoningMaxTokensStaysAdaptive(t *testing.T) {
	request := dto.GeneralOpenAIRequest{
		Model:     "claude-opus-4-7",
		Reasoning: []byte(`{"max_tokens":1280}`),
		Messages: []dto.Message{
			{Role: "user", Content: "hi"},
		},
	}

	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	require.NotNil(t, claudeRequest.Thinking)
	require.Equal(t, "adaptive", claudeRequest.Thinking.Type)
	// relaykit 渲染器把预算折算成档位：<=8192 的预算换算为 medium（旧的本地
	// 实现是 <1536 一律 low）；4.7 的硬约束（只能 adaptive、清采样参数）不变。
	require.JSONEq(t, `{"effort":"medium"}`, string(claudeRequest.OutputConfig))
	require.Nil(t, claudeRequest.Temperature)
	require.Nil(t, claudeRequest.TopP)
	require.Nil(t, claudeRequest.TopK)
}

// cache_control 是应用接受的 OpenRouter 扩展，用于标记可缓存前缀。重建
// Claude 内容块时丢失它会让提示缓存静默失效、输入成本上升。
func TestConvertOpenAIRequestToClaude_PreservesCacheControlOnTextBlocks(t *testing.T) {
	cacheControl := []byte(`{"type":"ephemeral"}`)
	content, err := common.Marshal([]dto.MediaContent{
		{Type: "text", Text: "stable prefix", CacheControl: cacheControl},
		{Type: "text", Text: "volatile suffix"},
	})
	require.NoError(t, err)
	request := dto.GeneralOpenAIRequest{
		Model: "claude-sonnet-4-5",
		Messages: []dto.Message{
			{Role: "system", Content: "You are concise."},
			{Role: "user", Content: content},
		},
	}

	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	require.Len(t, claudeRequest.Messages, 1)
	blocks, ok := claudeRequest.Messages[0].Content.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, blocks, 2)
	require.JSONEq(t, `{"type":"ephemeral"}`, string(blocks[0].CacheControl))
	require.Empty(t, blocks[1].CacheControl)
}

func TestConvertOpenAIRequestToClaude_PreservesCacheControlOnSystemBlocks(t *testing.T) {
	content, err := common.Marshal([]dto.MediaContent{
		{Type: "text", Text: "stable instructions", CacheControl: []byte(`{"type":"ephemeral","ttl":"1h"}`)},
	})
	require.NoError(t, err)
	request := dto.GeneralOpenAIRequest{
		Model: "claude-sonnet-4-5",
		Messages: []dto.Message{
			{Role: "system", Content: content},
			{Role: "user", Content: "hi"},
		},
	}

	claudeRequest, err := convertOpenAIRequestToClaude(nil, request)
	require.NoError(t, err)
	systemBlocks, ok := claudeRequest.System.([]dto.ClaudeMediaMessage)
	require.True(t, ok)
	require.Len(t, systemBlocks, 1)
	require.JSONEq(t, `{"type":"ephemeral","ttl":"1h"}`, string(systemBlocks[0].CacheControl))
}

func TestValidateClaudeResponseForOpenAIRejectsMalformedBlocks(t *testing.T) {
	for _, block := range []dto.ClaudeMediaMessage{
		{Type: "tool_use", Name: "lookup"},
		{Type: "redacted_thinking"},
		{Type: "future_block"},
		{Type: ""},
	} {
		err := ValidateClaudeResponseForOpenAI(&dto.ClaudeResponse{Content: []dto.ClaudeMediaMessage{block}})
		require.Error(t, err)
	}
	require.NoError(t, ValidateClaudeResponseForOpenAI(&dto.ClaudeResponse{Content: []dto.ClaudeMediaMessage{
		{Type: "text"}, {Type: "thinking"}, {Type: "server_tool_use"},
	}}))
}

func TestNonStreamClaudeStopReasonNormalizesEmptyToStop(t *testing.T) {
	normalized, err := withNormalizedClaudeStopReason(&dto.ClaudeResponse{Type: "message"})
	require.NoError(t, err)
	converted := ResponseClaude2OpenAI(normalized)
	require.Len(t, converted.Choices, 1)
	require.Equal(t, "stop", converted.Choices[0].FinishReason)
}

func TestValidateClaudeResponseForOpenAIRejectsNonObjectToolUseInput(t *testing.T) {
	for _, input := range []any{[]any{1, 2}, "text", 3, true} {
		err := ValidateClaudeResponseForOpenAI(&dto.ClaudeResponse{Content: []dto.ClaudeMediaMessage{
			{Type: "tool_use", Id: "call_1", Name: "lookup", Input: input},
		}})
		require.Error(t, err, "input %v", input)
		require.Contains(t, err.Error(), "JSON object")
	}
	// A missing input is normalized to "{}" by the converter and stays valid.
	require.NoError(t, ValidateClaudeResponseForOpenAI(&dto.ClaudeResponse{Content: []dto.ClaudeMediaMessage{
		{Type: "tool_use", Id: "call_1", Name: "lookup"},
	}}))
}

func TestResponseClaude2OpenAINilToolUseInputBecomesEmptyObject(t *testing.T) {
	converted := ResponseClaude2OpenAI(&dto.ClaudeResponse{
		Type:       "message",
		StopReason: "tool_use",
		Content: []dto.ClaudeMediaMessage{
			{Type: "tool_use", Id: "call_1", Name: "lookup"},
		},
	})
	require.Len(t, converted.Choices, 1)
	calls := converted.Choices[0].Message.ParseToolCalls()
	require.Len(t, calls, 1)
	require.Equal(t, "{}", calls[0].Function.Arguments)
}
