package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	relayconvert "github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/require"
)

func TestIsDeepSeekModelNameRecognizesProviderAliases(t *testing.T) {
	for _, model := range []string{
		"deepseek-v4-flash",
		"deepseek-ai/DeepSeek-R1-0528",
		"provider/deepseek-v4-pro",
		"openrouter/deepseek/deepseek-r1",
		"provider:deepseek-v4-flash",
		"bedrock.deepseek.r1-v1:0",
		"bedrock.deepseek-r1",
	} {
		if !IsDeepSeekModelName(model) {
			t.Errorf("model %q should be recognized", model)
		}
	}
	for _, model := range []string{"notdeepseek-model", "notdeepseek.model", "some-provider/gpt-5.6"} {
		if IsDeepSeekModelName(model) {
			t.Errorf("model %q should not be recognized", model)
		}
	}
}

func TestGeminiToOpenAIRequestPreservesThoughtTextAndFunctionResponseID(t *testing.T) {
	responseID, err := common.Marshal("call_weather")
	require.NoError(t, err)

	request := &dto.GeminiChatRequest{
		Contents: []dto.GeminiChatContent{
			{
				Role: "model",
				Parts: []dto.GeminiPart{
					{Thought: true, Text: "I need the weather tool."},
					{Text: "I will check it."},
					{FunctionCall: &dto.FunctionCall{
						ID:           "call_weather",
						FunctionName: "get_weather",
						Arguments:    map[string]any{"city": "Hangzhou"},
					}},
				},
			},
			{
				Role: "user",
				Parts: []dto.GeminiPart{{FunctionResponse: &dto.GeminiFunctionResponse{
					ID:       responseID,
					Name:     "get_weather",
					Response: map[string]interface{}{"temperature": 24},
				}}},
			},
		},
	}

	openAIRequest, err := GeminiToOpenAIRequest(request, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.6-luna"}})
	require.NoError(t, err)
	require.Len(t, openAIRequest.Messages, 2)

	assistant := openAIRequest.Messages[0]
	require.Equal(t, "assistant", assistant.Role)
	require.Equal(t, "I will check it.", assistant.StringContent())
	require.Equal(t, "I need the weather tool.", assistant.GetReasoningContent())
	calls := assistant.ParseToolCalls()
	require.Len(t, calls, 1)
	require.Equal(t, "call_weather", calls[0].ID)
	require.Equal(t, "get_weather", calls[0].Function.Name)

	toolMessage := openAIRequest.Messages[1]
	require.Equal(t, "tool", toolMessage.Role)
	require.Equal(t, "call_weather", toolMessage.ToolCallId)
	require.JSONEq(t, `{"temperature":24}`, toolMessage.StringContent())
}

func TestGeminiToOpenAIRequestPreservesTextAlongsideFunctionCall(t *testing.T) {
	request := &dto.GeminiChatRequest{
		Contents: []dto.GeminiChatContent{{
			Role: "model",
			Parts: []dto.GeminiPart{
				{Text: "Before calling."},
				{FunctionCall: &dto.FunctionCall{
					FunctionName: "lookup",
					Arguments:    map[string]any{"q": "status"},
				}},
			},
		}},
	}

	openAIRequest, err := GeminiToOpenAIRequest(request, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.6-luna"}})
	require.NoError(t, err)
	require.Len(t, openAIRequest.Messages, 1)
	require.Equal(t, "Before calling.", openAIRequest.Messages[0].StringContent())
	require.Len(t, openAIRequest.Messages[0].ParseToolCalls(), 1)
}

func TestGeminiToOpenAIRequestPreservesFunctionResponseAndTextOrder(t *testing.T) {
	responseID, err := common.Marshal("call_lookup")
	require.NoError(t, err)
	request := &dto.GeminiChatRequest{
		Contents: []dto.GeminiChatContent{
			{Role: "model", Parts: []dto.GeminiPart{{FunctionCall: &dto.FunctionCall{
				ID:           "call_lookup",
				FunctionName: "lookup",
				Arguments:    map[string]any{"q": "status"},
			}}}},
			{Role: "user", Parts: []dto.GeminiPart{
				{FunctionResponse: &dto.GeminiFunctionResponse{
					ID:       responseID,
					Name:     "lookup",
					Response: map[string]any{"ok": true},
				}},
				{Text: "Now summarize the result."},
			}},
		},
	}

	converted, err := GeminiToOpenAIRequest(request, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.6-luna"}})
	require.NoError(t, err)
	require.Len(t, converted.Messages, 3)
	require.Equal(t, "assistant", converted.Messages[0].Role)
	require.Equal(t, "tool", converted.Messages[1].Role)
	require.Equal(t, "call_lookup", converted.Messages[1].ToolCallId)
	require.Equal(t, "user", converted.Messages[2].Role)
	require.Equal(t, "Now summarize the result.", converted.Messages[2].StringContent())
}

func TestGeminiToOpenAIRequestRejectsUnknownFunctionResponseID(t *testing.T) {
	responseID, err := common.Marshal("call_missing")
	require.NoError(t, err)
	request := &dto.GeminiChatRequest{
		Contents: []dto.GeminiChatContent{{
			Role: "user",
			Parts: []dto.GeminiPart{{FunctionResponse: &dto.GeminiFunctionResponse{
				ID:       responseID,
				Name:     "lookup",
				Response: map[string]any{"ok": true},
			}}},
		}},
	}

	_, err = GeminiToOpenAIRequest(request, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.6-luna"}})
	require.Error(t, err)
	require.Contains(t, err.Error(), "unknown functionCall id")
}

func TestGeminiToOpenAIRequestRejectsFunctionResponseNameMismatch(t *testing.T) {
	responseID, err := common.Marshal("call_lookup")
	require.NoError(t, err)
	request := &dto.GeminiChatRequest{
		Contents: []dto.GeminiChatContent{
			{Role: "model", Parts: []dto.GeminiPart{{FunctionCall: &dto.FunctionCall{
				ID:           "call_lookup",
				FunctionName: "lookup",
				Arguments:    map[string]any{},
			}}}},
			{Role: "user", Parts: []dto.GeminiPart{{FunctionResponse: &dto.GeminiFunctionResponse{
				ID:       responseID,
				Name:     "other",
				Response: map[string]any{"ok": true},
			}}}},
		},
	}

	_, err = GeminiToOpenAIRequest(request, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.6-luna"}})
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not match functionCall")
}

func TestResponseOpenAI2GeminiPreservesReasoningTextAndToolCalls(t *testing.T) {
	reasoning := "decide before calling"
	message := dto.Message{Role: "assistant", ReasoningContent: &reasoning, Content: "visible"}
	message.SetToolCalls([]dto.ToolCallRequest{{
		ID:   "call_1",
		Type: "function",
		Function: dto.FunctionRequest{
			Name:      "lookup",
			Arguments: `{"q":"status"}`,
		},
	}})

	converted := ResponseOpenAI2Gemini(&dto.OpenAITextResponse{
		Model: "gpt-5.6-luna",
		Choices: []dto.OpenAITextResponseChoice{{
			Index:        0,
			Message:      message,
			FinishReason: "tool_calls",
		}},
	}, &relaycommon.RelayInfo{})

	require.Len(t, converted.Candidates, 1)
	parts := converted.Candidates[0].Content.Parts
	require.Len(t, parts, 3)
	require.True(t, parts[0].Thought)
	require.Equal(t, reasoning, parts[0].Text)
	require.Equal(t, "visible", parts[1].Text)
	require.NotNil(t, parts[2].FunctionCall)
}

func TestStreamResponseOpenAI2GeminiPreservesReasoningTextAndToolCalls(t *testing.T) {
	reasoning := "thinking"
	content := "answer"
	response := StreamResponseOpenAI2Gemini(&dto.ChatCompletionsStreamResponse{
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Index: 0,
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
				Content:          &content,
				ReasoningContent: &reasoning,
				ToolCalls: []dto.ToolCallResponse{{
					ID:   "call_1",
					Type: "function",
					Function: dto.FunctionResponse{
						Name:      "lookup",
						Arguments: `{"q":"status"}`,
					},
				}},
			},
		}},
	}, &relaycommon.RelayInfo{})

	require.NotNil(t, response)
	require.Len(t, response.Candidates, 1)
	parts := response.Candidates[0].Content.Parts
	require.Len(t, parts, 3)
	require.True(t, parts[0].Thought)
	require.Equal(t, reasoning, parts[0].Text)
	require.Equal(t, content, parts[1].Text)
	require.NotNil(t, parts[2].FunctionCall)
}

func TestStreamResponseOpenAI2GeminiRejectsUnknownFinishReason(t *testing.T) {
	// 第 9 项（9.1 第 8 条）：流式 finish_reason 严格校验由宿主共享助手在调
	// relaykit 之前执行。
	finishReason := "refusal"
	frame := &dto.ChatCompletionsStreamResponse{
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			FinishReason: &finishReason,
		}},
	}
	err := NormalizeOpenAIFinishReasonsForGeminiStream(frame)

	require.Error(t, err)
	require.Contains(t, err.Error(), "finish_reason")
}

func TestStreamResponseOpenAI2GeminiRejectsIncompleteToolCall(t *testing.T) {
	// 9.1 第 7 条族（流式 tool_call 缺 name 报错）的裁定=保留本地严格性：
	// 宿主前置校验在调 relaykit 之前执行，relaykit 会产出缺 name 的
	// functionCall。
	frame := &dto.ChatCompletionsStreamResponse{
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
				ToolCalls: []dto.ToolCallResponse{{
					ID: "call_1",
					Function: dto.FunctionResponse{
						Arguments: `{"q":"status"}`,
					},
				}},
			},
		}},
	}
	err := ValidateOpenAIStreamToolCallsForGemini(&relaycommon.RelayInfo{}, frame)

	require.Error(t, err)
	require.Contains(t, err.Error(), "requires id and function name")
}

func TestStreamResponseOpenAI2GeminiBuffersToolArgumentDeltas(t *testing.T) {
	// 批 2 形态：流式转换走 relaykit 的 per-attempt 状态机（生产
	// convertChatChunkToGemini 的同一路径），参数分片在状态机内累积。
	info := &relaycommon.RelayInfo{}
	state := newGeminiStreamStateForTest(t)
	convertGeminiStreamChunkForTest(t, info, &state, &dto.ChatCompletionsStreamResponse{
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Index: 0,
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
				ToolCalls: []dto.ToolCallResponse{{
					Index: common.GetPointer(0),
					ID:    "call_1",
					Type:  "function",
					Function: dto.FunctionResponse{
						Name:      "lookup",
						Arguments: `{"q"`,
					},
				}},
			},
		}},
	})

	convertGeminiStreamChunkForTest(t, info, &state, &dto.ChatCompletionsStreamResponse{
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Index: 0,
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
				ToolCalls: []dto.ToolCallResponse{{
					Index:    common.GetPointer(0),
					Function: dto.FunctionResponse{Arguments: `:"status"}`},
				}},
			},
		}},
	})

	finishReason := "tool_calls"
	converted := convertGeminiStreamChunkForTest(t, info, &state, &dto.ChatCompletionsStreamResponse{
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Index:        0,
			FinishReason: &finishReason,
		}},
	})
	require.NotNil(t, converted)
	require.Len(t, converted.Candidates, 1)
	require.Len(t, converted.Candidates[0].Content.Parts, 1)
	require.Equal(t, "call_1", converted.Candidates[0].Content.Parts[0].FunctionCall.ID)
	require.Equal(t, "lookup", converted.Candidates[0].Content.Parts[0].FunctionCall.FunctionName)
	require.Equal(t, map[string]interface{}{"q": "status"}, converted.Candidates[0].Content.Parts[0].FunctionCall.Arguments)
	require.Equal(t, "STOP", *converted.Candidates[0].FinishReason)
}

// newGeminiStreamStateForTest / convertGeminiStreamChunkForTest 镜像生产
// convertChatChunkToGemini：normalize → 严格校验 → 状态机转换，取最后一个
// 非空 Gemini 响应。
func newGeminiStreamStateForTest(t *testing.T) *relayconvert.ResponseStreamState {
	t.Helper()
	state, err := relayconvert.NewResponseStreamState(types.RelayFormatOpenAI, types.RelayFormatGemini, relayconvert.ResponseStreamOptions{})
	require.NoError(t, err)
	return state
}

func convertGeminiStreamChunkForTest(t *testing.T, info *relaycommon.RelayInfo, state **relayconvert.ResponseStreamState, chunk *dto.ChatCompletionsStreamResponse) *dto.GeminiChatResponse {
	t.Helper()
	require.NoError(t, NormalizeOpenAIFinishReasonsForGeminiStream(chunk))
	require.NoError(t, ValidateOpenAIStreamToolCallsForGemini(info, chunk))
	results, err := relayconvert.ConvertStreamResponseChunk(nil, info, *state, chunk)
	require.NoError(t, err)
	var out *dto.GeminiChatResponse
	for _, result := range results {
		if value, ok := result.Value.(*dto.GeminiChatResponse); ok && value != nil {
			out = value
		}
	}
	return out
}

func TestStreamResponseOpenAI2GeminiRejectsIncompleteToolArgumentsAtFinish(t *testing.T) {
	// 9.1 流式严格性（裁定=保留，批 3 落状态机侧）：跨 chunk 累积的参数在
	// finish 时不是完整 JSON object，由状态机 finishChoice 报错，不再包成
	// {"arguments": <raw>} 静默降级。
	info := &relaycommon.RelayInfo{}
	state := newGeminiStreamStateForTest(t)
	convertGeminiStreamChunkForTest(t, info, &state, &dto.ChatCompletionsStreamResponse{
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Index: 0,
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
				ToolCalls: []dto.ToolCallResponse{{
					Index: common.GetPointer(0),
					ID:    "call_1",
					Type:  "function",
					Function: dto.FunctionResponse{
						Name:      "lookup",
						Arguments: `{"q"`,
					},
				}},
			},
		}},
	})
	finishReason := "tool_calls"
	_, err := relayconvert.ConvertStreamResponseChunk(nil, info, state, &dto.ChatCompletionsStreamResponse{
		Choices: []dto.ChatCompletionsStreamResponseChoice{{Index: 0, FinishReason: &finishReason}},
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "complete JSON object")
}

func TestStreamResponseOpenAI2GeminiPreservesUsageOnlyChunk(t *testing.T) {
	info := &relaycommon.RelayInfo{}
	state := newGeminiStreamStateForTest(t)
	converted := convertGeminiStreamChunkForTest(t, info, &state, &dto.ChatCompletionsStreamResponse{
		Usage: &dto.Usage{PromptTokens: 11, CompletionTokens: 7, TotalTokens: 18},
	})
	require.NotNil(t, converted)
	require.Empty(t, converted.Candidates)
	require.Equal(t, 11, converted.UsageMetadata.PromptTokenCount)
	require.Equal(t, 7, converted.UsageMetadata.CandidatesTokenCount)
	require.Equal(t, 18, converted.UsageMetadata.TotalTokenCount)

	results, err := relayconvert.FinalizeStreamResponse(nil, info, state)
	require.NoError(t, err)
	require.Empty(t, results)
}

func TestClaudeToOpenAIRequestRejectsMalformedToolList(t *testing.T) {
	_, err := ClaudeToOpenAIRequest(dto.ClaudeRequest{
		Model: "gpt-5.6-luna",
		Tools: map[string]any{"name": "lookup"},
	}, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.6-luna"}})

	require.Error(t, err)
	// 批 2 形态：畸形工具列表由 relaykit 的 hosted-tool 解码器先报错
	// （"invalid Claude tools"）；基线文案是 "failed to parse Claude tools"，
	// 行为同为 fail-closed，仅归因层与措辞不同。
	require.Contains(t, err.Error(), "invalid Claude tools")
}

func TestGeminiToOpenAIRequestRejectsMalformedTools(t *testing.T) {
	request := &dto.GeminiChatRequest{
		Tools: common.RawMessage(`{"functionDeclarations":"invalid"}`),
	}

	_, err := GeminiToOpenAIRequest(request, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.6-luna"}})
	require.Error(t, err)
	require.Contains(t, err.Error(), "functionDeclarations")
}

func TestClaudeToOpenAIRequestAcceptsSystemRoleInsideMessages(t *testing.T) {
	environmentText := "# Environment\nYou have been invoked in the following environment"
	request := dto.ClaudeRequest{
		Model: "gpt-5.6-luna",
		System: []dto.ClaudeMediaMessage{{
			Type: "text", Text: common.GetPointer("top-level system"),
		}},
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "hello"},
			{Role: "system", Content: []dto.ClaudeMediaMessage{{
				Type: "text", Text: common.GetPointer(environmentText),
			}}},
		},
	}

	converted, err := ClaudeToOpenAIRequest(request, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.6-luna"}})
	require.NoError(t, err)
	require.Len(t, converted.Messages, 3)
	require.Equal(t, "system", converted.Messages[0].Role)
	require.Equal(t, "user", converted.Messages[1].Role)
	require.Equal(t, "system", converted.Messages[2].Role)
	require.Equal(t, environmentText, converted.Messages[2].StringContent())
}

func TestClaudeToOpenAIRequestRejectsUnknownRoleInsideMessages(t *testing.T) {
	request := dto.ClaudeRequest{
		Model: "gpt-5.6-luna",
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "hello"},
			{Role: "tool", Content: "result"},
		},
	}

	_, err := ClaudeToOpenAIRequest(request, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.6-luna"}})
	require.Error(t, err)
	require.Contains(t, err.Error(), `role "tool" is not supported`)
}

func TestClaudeToOpenAIRequestNormalizesNilToolInputToObject(t *testing.T) {
	request := dto.ClaudeRequest{
		Model: "gpt-5.6-luna",
		Messages: []dto.ClaudeMessage{{
			Role: "assistant",
			Content: []dto.ClaudeMediaMessage{{
				Type: "tool_use",
				Id:   "toolu_1",
				Name: "lookup",
			}},
		}},
	}

	converted, err := ClaudeToOpenAIRequest(request, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.6-luna"}})
	require.NoError(t, err)
	calls := converted.Messages[0].ParseToolCalls()
	require.Len(t, calls, 1)
	require.JSONEq(t, `{}`, calls[0].Function.Arguments)
}

func TestGeminiToOpenAIRequestMapsGenerationParameters(t *testing.T) {
	topP := 0.0
	topK := 16.0
	maxTokens := uint(128)
	presencePenalty := float32(-0.25)
	frequencyPenalty := float32(0.5)
	candidateCount := 1
	request := &dto.GeminiChatRequest{
		Contents: []dto.GeminiChatContent{{Role: "user", Parts: []dto.GeminiPart{{Text: "hello"}}}},
		GenerationConfig: dto.GeminiChatGenerationConfig{
			TopP:             &topP,
			TopK:             &topK,
			MaxOutputTokens:  &maxTokens,
			PresencePenalty:  &presencePenalty,
			FrequencyPenalty: &frequencyPenalty,
			CandidateCount:   &candidateCount,
		},
	}

	converted, err := GeminiToOpenAIRequest(request, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.6-luna"}})
	require.NoError(t, err)
	require.NotNil(t, converted.TopP)
	require.Equal(t, 0.0, *converted.TopP)
	require.NotNil(t, converted.TopK)
	require.Equal(t, 16, *converted.TopK)
	require.Equal(t, maxTokens, *converted.MaxTokens)
	require.Equal(t, -0.25, *converted.PresencePenalty)
	require.Equal(t, 0.5, *converted.FrequencyPenalty)
	require.Equal(t, 1, *converted.N)
}

func TestGeminiToOpenAIRequestRejectsNonObjectResponseSchema(t *testing.T) {
	_, err := GeminiToOpenAIRequest(&dto.GeminiChatRequest{
		GenerationConfig: dto.GeminiChatGenerationConfig{ResponseSchema: "invalid"},
	}, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.6-luna"}})

	require.Error(t, err)
	require.Contains(t, err.Error(), "response schema")
}

func TestGeminiToOpenAIRequestRejectsUnrepresentableToolConfigFields(t *testing.T) {
	_, err := GeminiToOpenAIRequest(&dto.GeminiChatRequest{
		ToolConfig: &dto.ToolConfig{
			FunctionCallingConfig: &dto.FunctionCallingConfig{Mode: "AUTO", AllowedFunctionNames: []string{"lookup"}},
		},
	}, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.6-luna"}})

	require.Error(t, err)
	require.Contains(t, err.Error(), "allowedFunctionNames")
}

func TestGeminiToOpenAIRequestRejectsFunctionResponseMetadata(t *testing.T) {
	_, err := GeminiToOpenAIRequest(&dto.GeminiChatRequest{
		Contents: []dto.GeminiChatContent{{
			Role: "user",
			Parts: []dto.GeminiPart{{FunctionResponse: &dto.GeminiFunctionResponse{
				Name:         "lookup",
				Response:     map[string]interface{}{"ok": true},
				WillContinue: common.RawMessage(`true`),
			}}},
		}},
	}, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.6-luna"}})

	require.Error(t, err)
	require.Contains(t, err.Error(), "willContinue")
}

func TestResponseOpenAI2GeminiRejectsMalformedToolArguments(t *testing.T) {
	message := dto.Message{Role: "assistant", Content: ""}
	message.SetToolCalls([]dto.ToolCallRequest{{
		ID:   "call_bad",
		Type: "function",
		Function: dto.FunctionRequest{
			Name:      "lookup",
			Arguments: "not-json",
		},
	}})

	err := ValidateOpenAITextToolCallsForGemini(&dto.OpenAITextResponse{
		Model:   "gpt-5.6-luna",
		Choices: []dto.OpenAITextResponseChoice{{Message: message, FinishReason: "tool_calls"}},
	})

	require.Error(t, err)
	require.Contains(t, err.Error(), "arguments must be a JSON object")
}

// gemini-cli（Google 官方 SDK）发送的 systemInstruction 带 role "user"；
// Google Gemini API 接受该形态。网关转换器此前只放行空或 "system"，
// role="user" 直接 500 convert_request_failed，导致 gemini-cli 整条链不可用。
func TestGeminiToOpenAIRequestAcceptsSystemInstructionRoleUser(t *testing.T) {
	request := &dto.GeminiChatRequest{
		SystemInstructions: &dto.GeminiChatContent{
			Role:  "user",
			Parts: []dto.GeminiPart{{Text: "You are a test agent."}},
		},
		Contents: []dto.GeminiChatContent{
			{Role: "user", Parts: []dto.GeminiPart{{Text: "hi"}}},
		},
	}
	result, err := GeminiToOpenAIRequest(request, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.6-luna"}})
	require.NoError(t, err, "systemInstruction role user must be accepted like the Gemini API does")
	require.Len(t, result.Messages, 2)
	require.Equal(t, "system", result.Messages[0].Role)
	require.Equal(t, "You are a test agent.", result.Messages[0].StringContent())
	require.Equal(t, "user", result.Messages[1].Role)
}

// gemini-cli 在多轮工具流程中会把上一轮响应的 parts 原样回传，其中带
// thoughtSignature（Gemini 用来绑定思考链的标识性元数据）。OpenAI Chat
// Completions 没有对应字段，但签名不含内容：转换时应丢弃而不是整单拒绝，
// 否则 gemini-cli 的任何一次工具调用之后都会 500。
func TestGeminiToOpenAIRequestDropsThoughtSignatureOnReplay(t *testing.T) {
	request := &dto.GeminiChatRequest{
		Contents: []dto.GeminiChatContent{
			{Role: "user", Parts: []dto.GeminiPart{{Text: "create the file"}}},
			{
				Role: "model",
				Parts: []dto.GeminiPart{
					{Thought: true, Text: "I should use the write tool.", ThoughtSignature: []byte(`"sig-1"`)},
					{
						FunctionCall:     &dto.FunctionCall{ID: "call_w1", FunctionName: "write_file"},
						ThoughtSignature: []byte(`"sig-2"`),
					},
					{ThoughtSignature: []byte(`"sig-3"`)},
				},
			},
			{
				Role: "user",
				Parts: []dto.GeminiPart{{FunctionResponse: &dto.GeminiFunctionResponse{
					ID:       []byte(`"call_w1"`),
					Name:     "write_file",
					Response: map[string]interface{}{"ok": true},
				}}},
			},
		},
	}
	result, err := GeminiToOpenAIRequest(request, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.6-luna"}})
	require.NoError(t, err, "thoughtSignature is metadata; conversion must not reject the replay")
	require.Len(t, result.Messages, 3)
	assistant := result.Messages[1]
	require.Equal(t, "assistant", assistant.Role)
	require.Equal(t, "I should use the write tool.", assistant.GetReasoningContent())
	calls := assistant.ParseToolCalls()
	require.Len(t, calls, 1)
	require.Equal(t, "write_file", calls[0].Function.Name)
	require.Equal(t, "tool", result.Messages[2].Role)
}

func TestValidateOpenAITextToolCallsForGeminiRejectsMalformedToolCallsPayload(t *testing.T) {
	// 基线用 ParseToolCallsStrict：tool_calls 不是数组时报错。宽松解析会把
	// 畸形负载当成空工具列表，工具调用被静默丢弃。
	message := dto.Message{Role: "assistant", Content: ""}
	message.ToolCalls = common.RawMessage(`{"id":"call_1"}`)

	err := ValidateOpenAITextToolCallsForGemini(&dto.OpenAITextResponse{
		Choices: []dto.OpenAITextResponseChoice{{
			Index:   0,
			Message: message,
		}},
	})

	require.Error(t, err)
	require.Contains(t, err.Error(), "tool_calls")
}

func TestValidateOpenAIStreamToolCallsForGeminiRejectsUnsupportedToolCallType(t *testing.T) {
	frame := &dto.ChatCompletionsStreamResponse{
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
				ToolCalls: []dto.ToolCallResponse{{
					ID:   "call_1",
					Type: "custom",
					Function: dto.FunctionResponse{
						Name: "lookup",
					},
				}},
			},
		}},
	}

	err := ValidateOpenAIStreamToolCallsForGemini(&relaycommon.RelayInfo{}, frame)

	require.Error(t, err)
	require.Contains(t, err.Error(), "custom")
}

func TestValidateOpenAIStreamToolCallsForGeminiRejectsParallelCallsWithoutIndex(t *testing.T) {
	frame := &dto.ChatCompletionsStreamResponse{
		Choices: []dto.ChatCompletionsStreamResponseChoice{{
			Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
				ToolCalls: []dto.ToolCallResponse{
					{
						ID:   "call_1",
						Type: "function",
						Function: dto.FunctionResponse{
							Name: "lookup",
						},
					},
					{
						ID:   "call_2",
						Type: "function",
						Function: dto.FunctionResponse{
							Name: "search",
						},
					},
				},
			},
		}},
	}

	err := ValidateOpenAIStreamToolCallsForGemini(&relaycommon.RelayInfo{}, frame)

	require.Error(t, err)
	require.Contains(t, err.Error(), "index")
}
