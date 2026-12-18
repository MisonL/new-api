package geminichat

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/internal/convdiag"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/internal/jsonutil"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
)

func GeminiGenerateContentRequestToOpenAIChat(ctx context.Context, geminiRequest *dto.GeminiChatRequest, info convmeta.Meta) (*dto.GeneralOpenAIRequest, error) {
	if geminiRequest == nil {
		return nil, fmt.Errorf("Gemini request is nil")
	}
	modelName := ""
	isStream := false
	if info != nil {
		isStream = info.GetIsStream()
	}
	modelName = convmeta.UpstreamModelName(info)
	openaiRequest := &dto.GeneralOpenAIRequest{
		Model:  modelName,
		Stream: kitutil.GetPointer(isStream),
	}
	sourceModelName := modelName
	if info != nil && info.GetOriginModelName() != "" {
		sourceModelName = info.GetOriginModelName()
	}
	opts := convmeta.OptionsOf(info)
	preserveSuffix := opts.ShouldPreserveThinkingSuffix(sourceModelName)
	// Capability lookups need the unsuffixed Gemini model the client addressed.
	// The host already folded any alias into ReasoningState; mirror its parser
	// so gemini-pro-latest-thinking still resolves to gemini-pro-latest.
	baseSourceModel := sourceModelName
	if !preserveSuffix {
		baseSourceModel = reasoning.ParseModelModifiers(sourceModelName).Base
		if base, _, found, err := reasoning.ParseGeminiModelSuffix(baseSourceModel, opts.Gemini.ThinkingAdapterEnabled); err == nil && found {
			baseSourceModel = base
		}
	}
	if baseSourceModel != "" && geminiRequest.GenerationConfig.ThinkingConfig != nil {
		_, diagnostics, err := reasoning.NormalizeGeminiThinkingConfig(baseSourceModel, &geminiRequest.GenerationConfig)
		if err != nil {
			return nil, reasoning.AsClientError(err)
		}
		convdiag.Add(ctx, diagnostics...)
	}
	reasoningIntent, diagnostics, err := reasoning.FromGemini(geminiRequest)
	if err != nil {
		return nil, reasoning.AsClientError(err)
	}
	convdiag.Add(ctx, diagnostics...)
	if !preserveSuffix {
		if suffix := reasoning.IntentFromState(convmeta.ReasoningStateOf(info)); !suffix.IsEmpty() {
			reasoningIntent, diagnostics, err = reasoning.MergeExplicitAndSuffix(reasoningIntent, suffix, sourceModelName)
			if err != nil {
				return nil, reasoning.AsClientError(err)
			}
			convdiag.Add(ctx, diagnostics...)
		}
	}
	reasoningIntent = reasoning.ResolveGeminiDefault(baseSourceModel, reasoningIntent)
	effectiveEffort := reasoning.EffectiveEffort(reasoningIntent)
	if err := reasoning.ApplyToOpenAIChat(openaiRequest, reasoningIntent); err != nil {
		return nil, reasoning.AsClientError(err)
	}
	if effectiveEffort != "" && info != nil {
		info.SetReasoningEffort(string(effectiveEffort))
	}

	callHistory := newGeminiFunctionCallHistory(geminiRequest.Contents)
	var messages []dto.Message
	for _, content := range geminiRequest.Contents {
		message := dto.Message{
			Role: convertGeminiRoleToOpenAI(content.Role),
		}

		var mediaContents []dto.MediaContent
		var toolCalls []dto.ToolCallRequest
		var reasoningTexts []string
		// 本地补丁（LOCAL_PATCHES P-4.14/P-4.15/P-4.26，裁定=保留本地语义）：
		// 基线 flushMessage——文本/媒体、tool_calls 与 reasoning 同时落到一条
		// 消息（上游形态让 toolCalls 抑制文本）；functionResponse 之前先收口已
		// 累积的内容，tool 消息落在它原本的位置，不把所有 tool 消息排到末尾。
		// reasoningSeen 记录出现过 thought part（含显式空文本）：显式空
		// thought 必须回传为空的 reasoning_content，而不是被静默丢弃。
		reasoningSeen := false
		flushMessage := func() {
			if len(toolCalls) > 0 {
				message.SetToolCalls(toolCalls)
			}
			if len(mediaContents) == 1 && mediaContents[0].Type == "text" {
				message.Content = mediaContents[0].Text
			} else if len(mediaContents) > 0 {
				message.SetMediaContent(mediaContents)
			}
			if reasoningSeen {
				reasoningContent := strings.Join(reasoningTexts, "\n")
				message.ReasoningContent = &reasoningContent
			}
			if len(message.ParseContent()) > 0 || len(message.ToolCalls) > 0 || message.ReasoningContent != nil {
				messages = append(messages, message)
			}
			message = dto.Message{Role: convertGeminiRoleToOpenAI(content.Role)}
			mediaContents = nil
			toolCalls = nil
			reasoningTexts = nil
			reasoningSeen = false
		}
		for _, part := range content.Parts {
			if part.Text != "" {
				if part.Thought {
					reasoningTexts = append(reasoningTexts, part.Text)
					reasoningSeen = true
					continue
				}
				mediaContent := dto.MediaContent{
					Type: "text",
					Text: part.Text,
				}
				mediaContents = append(mediaContents, mediaContent)
			} else if part.Thought {
				// 显式空 thought：保留空 reasoning_content 回传语义（基线
				// reasoningSeen），不产出内容 part。
				reasoningSeen = true
			} else if part.InlineData != nil {
				if strings.TrimSpace(part.InlineData.MimeType) == "" || strings.TrimSpace(part.InlineData.Data) == "" {
					return nil, fmt.Errorf("Gemini contents.parts inlineData requires mimeType and data")
				}
				mediaContents = append(mediaContents, geminiInlineDataToChatMedia(part.InlineData))
			} else if part.FileData != nil {
				if strings.TrimSpace(part.FileData.FileUri) == "" {
					return nil, fmt.Errorf("Gemini contents.parts fileData requires fileUri")
				}
				mediaContents = append(mediaContents, geminiFileDataToChatMedia(part.FileData))
			} else if part.FunctionCall != nil {
				arguments, argsErr := geminiFunctionArgumentsJSON(part.FunctionCall.Arguments)
				if argsErr != nil {
					return nil, argsErr
				}
				toolCall := dto.ToolCallRequest{
					ID:   callHistory.add(part.FunctionCall),
					Type: "function",
					Function: dto.FunctionRequest{
						Name:      strings.TrimSpace(part.FunctionCall.FunctionName),
						Arguments: arguments,
					},
				}
				toolCalls = append(toolCalls, toolCall)
			} else if part.FunctionResponse != nil {
				flushMessage()
				toolMessage := dto.Message{
					Role:       "tool",
					ToolCallId: callHistory.match(part.FunctionResponse),
				}
				toolMessage.SetStringContent(jsonutil.ToJSONString(part.FunctionResponse.Response))
				messages = append(messages, toolMessage)
			} else if part.ExecutableCode != nil || part.CodeExecutionResult != nil {
				return nil, fmt.Errorf("Gemini contents.parts contains a field that cannot be represented by OpenAI Chat Completions")
			} else if len(part.ThoughtSignature) == 0 {
				// 空 part：既无内容也无可丢弃的签名，基线与本地均视为 malformed。
				return nil, fmt.Errorf("Gemini contents.parts has no supported content")
			}
		}
		flushMessage()
	}

	openaiRequest.Messages = messages

	if geminiRequest.GenerationConfig.Temperature != nil {
		openaiRequest.Temperature = geminiRequest.GenerationConfig.Temperature
	}
	if geminiRequest.GenerationConfig.TopP != nil {
		openaiRequest.TopP = kitutil.GetPointer(*geminiRequest.GenerationConfig.TopP)
	}
	if geminiRequest.GenerationConfig.TopK != nil {
		openaiRequest.TopK = kitutil.GetPointer(int(*geminiRequest.GenerationConfig.TopK))
	}
	if geminiRequest.GenerationConfig.MaxOutputTokens != nil && *geminiRequest.GenerationConfig.MaxOutputTokens > 0 {
		openaiRequest.MaxTokens = kitutil.GetPointer(*geminiRequest.GenerationConfig.MaxOutputTokens)
	}
	if len(geminiRequest.GenerationConfig.StopSequences) > 0 {
		openaiRequest.Stop = geminiRequest.GenerationConfig.StopSequences[:min(len(geminiRequest.GenerationConfig.StopSequences), 4)]
	}
	if geminiRequest.GenerationConfig.CandidateCount != nil {
		openaiRequest.N = kitutil.GetPointer(*geminiRequest.GenerationConfig.CandidateCount)
	}
	// 本地补丁（LOCAL_PATCHES P-4.14）：基线映射了 presence/frequency penalty，
	// 上游形态漏掉这两项。
	if geminiRequest.GenerationConfig.PresencePenalty != nil {
		openaiRequest.PresencePenalty = kitutil.GetPointer(float64(*geminiRequest.GenerationConfig.PresencePenalty))
	}
	if geminiRequest.GenerationConfig.FrequencyPenalty != nil {
		openaiRequest.FrequencyPenalty = kitutil.GetPointer(float64(*geminiRequest.GenerationConfig.FrequencyPenalty))
	}

	if len(geminiRequest.GetTools()) > 0 {
		var tools []dto.ToolCallRequest
		for _, tool := range geminiRequest.GetTools() {
			if tool.FunctionDeclarations == nil {
				continue
			}
			functionDeclarations, err := kitutil.Any2Type[[]dto.FunctionRequest](tool.FunctionDeclarations)
			if err != nil {
				kitutil.LogSystemError(fmt.Sprintf("failed to parse gemini function declarations: %v (type=%T)", err, tool.FunctionDeclarations))
				continue
			}
			for _, function := range functionDeclarations {
				openAITool := dto.ToolCallRequest{
					Type: "function",
					Function: dto.FunctionRequest{
						Name:        function.Name,
						Description: function.Description,
						Parameters:  function.Parameters,
					},
				}
				tools = append(tools, openAITool)
			}
		}
		if len(tools) > 0 {
			openaiRequest.Tools = tools
		}
	}

	// 本地补丁（LOCAL_PATCHES P-4.26，批 3 裁定=保留本地语义）：Gemini 的
	// responseMimeType/responseSchema 必须映射为 OpenAI ResponseFormat，否则
	// 结构化输出请求在上游失去 JSON 约束。responseJsonSchema 为 null 时与
	// 宿主 guard 一致视为未启用，不得把 json_object 覆盖成 schema:null。
	if geminiRequest.GenerationConfig.ResponseMimeType == "application/json" {
		openaiRequest.ResponseFormat = &dto.ResponseFormat{Type: "json_object"}
	}
	if geminiRequest.GenerationConfig.ResponseSchema != nil ||
		(geminiRequest.GenerationConfig.ResponseJsonSchema != nil &&
			!geminiJSONFieldDisabled(geminiRequest.GenerationConfig.ResponseJsonSchema)) {
		var schema any = geminiRequest.GenerationConfig.ResponseSchema
		if schema == nil {
			if err := kitutil.Unmarshal(geminiRequest.GenerationConfig.ResponseJsonSchema, &schema); err != nil {
				return nil, fmt.Errorf("failed to parse Gemini responseJsonSchema: %w", err)
			}
		}
		schemaRaw, err := kitutil.Marshal(map[string]any{"name": "response", "schema": schema})
		if err != nil {
			return nil, fmt.Errorf("failed to encode Gemini response schema: %w", err)
		}
		openaiRequest.ResponseFormat = &dto.ResponseFormat{Type: "json_schema", JsonSchema: schemaRaw}
	}

	if geminiRequest.SystemInstructions != nil {
		systemMessage := dto.Message{
			Role:    "system",
			Content: extractTextFromGeminiParts(geminiRequest.SystemInstructions.Parts),
		}
		openaiRequest.Messages = append([]dto.Message{systemMessage}, openaiRequest.Messages...)
	}

	return openaiRequest, nil
}

type geminiPendingFunctionCall struct {
	id   string
	name string
}

// geminiFunctionCallHistory keeps legacy Gemini histories without call IDs
// correlated across content boundaries. Named matching permits results for
// different parallel functions to arrive out of order; same-name calls use
// their original call order because old payloads contain no stronger identity.
type geminiFunctionCallHistory struct {
	reservedIDs map[string]struct{}
	pending     []geminiPendingFunctionCall
	nextID      int
}

func newGeminiFunctionCallHistory(contents []dto.GeminiChatContent) *geminiFunctionCallHistory {
	history := &geminiFunctionCallHistory{
		reservedIDs: make(map[string]struct{}),
		nextID:      1,
	}
	for _, content := range contents {
		for _, part := range content.Parts {
			if part.FunctionCall != nil {
				if id := strings.TrimSpace(part.FunctionCall.ID); id != "" {
					history.reservedIDs[id] = struct{}{}
				}
			}
			if part.FunctionResponse != nil {
				if id := kitutil.JsonRawMessageToString(part.FunctionResponse.ID); id != "" {
					history.reservedIDs[id] = struct{}{}
				}
			}
		}
	}
	return history
}

func (h *geminiFunctionCallHistory) add(call *dto.FunctionCall) string {
	id := strings.TrimSpace(call.ID)
	if id == "" {
		id = h.newFallbackID()
	}
	h.pending = append(h.pending, geminiPendingFunctionCall{id: id, name: strings.TrimSpace(call.FunctionName)})
	return id
}

func (h *geminiFunctionCallHistory) match(response *dto.GeminiFunctionResponse) string {
	if id := kitutil.JsonRawMessageToString(response.ID); id != "" {
		h.removePendingByID(id)
		return id
	}

	for i, call := range h.pending {
		responseName := strings.TrimSpace(response.Name)
		if responseName != "" && call.name != responseName {
			continue
		}
		h.pending = append(h.pending[:i], h.pending[i+1:]...)
		return call.id
	}
	return h.newFallbackID()
}

func (h *geminiFunctionCallHistory) removePendingByID(id string) {
	for i, call := range h.pending {
		if call.id != id {
			continue
		}
		h.pending = append(h.pending[:i], h.pending[i+1:]...)
		return
	}
}

func (h *geminiFunctionCallHistory) newFallbackID() string {
	for {
		id := fmt.Sprintf("call_%d", h.nextID)
		h.nextID++
		if _, exists := h.reservedIDs[id]; exists {
			continue
		}
		h.reservedIDs[id] = struct{}{}
		return id
	}
}

func convertGeminiRoleToOpenAI(geminiRole string) string {
	switch strings.TrimSpace(geminiRole) {
	case "user":
		return "user"
	case "model":
		return "assistant"
	case "function":
		return "function"
	default:
		return "user"
	}
}

func extractTextFromGeminiParts(parts []dto.GeminiPart) string {
	texts := make([]string, 0)
	for _, part := range parts {
		if part.Text != "" {
			texts = append(texts, part.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// geminiJSONFieldDisabled 判断原始 JSON 字段是否等同于未提供（空字节或
// 显式 null），与宿主 guard 的 geminiJSONFieldEnabled 判据一致。
func geminiJSONFieldDisabled(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}
