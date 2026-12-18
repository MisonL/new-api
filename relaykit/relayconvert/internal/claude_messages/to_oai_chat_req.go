package claudemessages

import (
	"context"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
)

const (
	webSearchMaxUsesLow    = 1
	webSearchMaxUsesMedium = 5
	webSearchMaxUsesHigh   = 10
)

type openRouterRequestReasoning struct {
	Enabled   *bool  `json:"enabled,omitempty"`
	Effort    string `json:"effort,omitempty"`
	MaxTokens int    `json:"max_tokens,omitempty"`
	Exclude   bool   `json:"exclude,omitempty"`
}

func ClaudeMessagesRequestToOpenAIChat(ctx context.Context, claudeRequest dto.ClaudeRequest, info convmeta.Meta) (*dto.GeneralOpenAIRequest, error) {
	openAIRequest := dto.GeneralOpenAIRequest{
		Model:       claudeRequest.Model,
		Temperature: claudeRequest.Temperature,
	}
	if claudeRequest.MaxTokens != nil {
		openAIRequest.MaxTokens = kitutil.GetPointer(*claudeRequest.MaxTokens)
	}
	if claudeRequest.TopP != nil {
		openAIRequest.TopP = kitutil.GetPointer(*claudeRequest.TopP)
	}
	if claudeRequest.TopK != nil {
		openAIRequest.TopK = kitutil.GetPointer(*claudeRequest.TopK)
	}
	if claudeRequest.Stream != nil {
		openAIRequest.Stream = kitutil.GetPointer(*claudeRequest.Stream)
	}
	reasoningIntent, effectiveEffort, err := claudeRequestReasoningIntent(ctx, &claudeRequest, info)
	if err != nil {
		return nil, reasoning.AsClientError(err)
	}

	isOpenRouter := convmeta.OptionsOf(info).OpenRouterDialect
	if isOpenRouter {
		if effort := claudeRequest.GetEfforts(); effort != "" {
			effortBytes, _ := kitutil.Marshal(effort)
			openAIRequest.Verbosity = effortBytes
		}
		if !reasoningIntent.IsEmpty() {
			var reasoningConfig openRouterRequestReasoning
			disabled := reasoningIntent.Mode == reasoning.ModeDisabled || reasoningIntent.Effort == reasoning.EffortNone
			enabled := !disabled
			reasoningConfig.Enabled = &enabled
			if enabled && reasoningIntent.BudgetTokens != nil && reasoningIntent.Mode != reasoning.ModeAdaptive {
				reasoningConfig = openRouterRequestReasoning{
					Enabled:   &enabled,
					MaxTokens: *reasoningIntent.BudgetTokens,
				}
			} else if enabled {
				reasoningConfig.Effort = string(reasoning.EffectiveEffort(reasoningIntent))
			}
			if reasoningIntent.IncludeThoughts != nil {
				reasoningConfig.Exclude = !*reasoningIntent.IncludeThoughts
			}
			reasoningJSON, err := kitutil.Marshal(reasoningConfig)
			if err != nil {
				return nil, fmt.Errorf("failed to marshal reasoning: %w", err)
			}
			openAIRequest.Reasoning = reasoningJSON
		}
	} else {
		if err := reasoning.ApplyToOpenAIChat(&openAIRequest, reasoningIntent); err != nil {
			return nil, reasoning.AsClientError(err)
		}
		if info != nil {
			// Keep the outgoing -thinking suffix so a cascaded downstream
			// new-api can recover reasoning intent from the model name. This
			// is an emission-side policy, not converter-side suffix parsing.
			thinkingSuffix := "-thinking"
			if strings.HasSuffix(info.GetOriginModelName(), thinkingSuffix) &&
				!strings.HasSuffix(openAIRequest.Model, thinkingSuffix) {
				openAIRequest.Model = openAIRequest.Model + thinkingSuffix
			}
		}
	}
	if info != nil && effectiveEffort != "" {
		info.SetReasoningEffort(string(effectiveEffort))
	}

	if len(claudeRequest.StopSequences) == 1 {
		openAIRequest.Stop = claudeRequest.StopSequences[0]
	} else if len(claudeRequest.StopSequences) > 1 {
		openAIRequest.Stop = claudeRequest.StopSequences
	}

	// 本地补丁（LOCAL_PATCHES P-4.18，裁定=保留本地严格性）：宿主基线
	// parseClaudeToolsForOpenAI 解析失败即报错；上游形态静默吞掉错误后按空
	// 工具列表转发。这里只保留解析失败的显式报错，其余校验（built-in 工具
	// 拒绝、缺名、默认 input_schema）随批 3 裁定。
	tools, err := kitutil.Any2Type[[]dto.Tool](claudeRequest.Tools)
	if err != nil {
		return nil, fmt.Errorf("failed to parse Claude tools: %w", err)
	}
	openAITools := make([]dto.ToolCallRequest, 0)
	for _, claudeTool := range tools {
		openAITool := dto.ToolCallRequest{
			Type: "function",
			Function: dto.FunctionRequest{
				Name:        claudeTool.Name,
				Description: claudeTool.Description,
				Parameters:  claudeTool.InputSchema,
			},
		}
		openAITools = append(openAITools, openAITool)
	}
	openAIRequest.Tools = openAITools

	openAIMessages := make([]dto.Message, 0)
	if claudeRequest.System != nil {
		if claudeRequest.IsStringSystem() && claudeRequest.GetStringSystem() != "" {
			openAIMessage := dto.Message{
				Role: "system",
			}
			openAIMessage.SetStringContent(claudeRequest.GetStringSystem())
			openAIMessages = append(openAIMessages, openAIMessage)
		} else {
			systems := claudeRequest.ParseSystem()
			if len(systems) > 0 {
				openAIMessage := dto.Message{
					Role: "system",
				}
				isOpenRouterClaude := isOpenRouter && strings.HasPrefix(convmeta.UpstreamModelName(info), "anthropic/claude")
				if isOpenRouterClaude {
					systemMediaMessages := make([]dto.MediaContent, 0, len(systems))
					for systemIndex, system := range systems {
						// 本地补丁（LOCAL_PATCHES P-4.17）：基线 system 块校验，
						// 非 text 块与缺 text 显式报错，不静默伪装成文本。
						if system.Type != "" && system.Type != "text" {
							return nil, fmt.Errorf("Claude system block[%d] type %q cannot be represented by OpenRouter", systemIndex, system.Type)
						}
						if system.Text == nil {
							return nil, fmt.Errorf("Claude system block[%d] text is required", systemIndex)
						}
						message := dto.MediaContent{
							Type:         "text",
							Text:         system.GetText(),
							CacheControl: system.CacheControl,
						}
						systemMediaMessages = append(systemMediaMessages, message)
					}
					openAIMessage.SetMediaContent(systemMediaMessages)
				} else {
					var systemStr strings.Builder
					for systemIndex, system := range systems {
						if system.Type != "" && system.Type != "text" {
							return nil, fmt.Errorf("Claude system block[%d] type %q cannot be represented by OpenAI Chat Completions", systemIndex, system.Type)
						}
						if system.Text == nil {
							return nil, fmt.Errorf("Claude system block[%d] text is required", systemIndex)
						}
						systemStr.WriteString(*system.Text)
					}
					openAIMessage.SetStringContent(systemStr.String())
				}
				openAIMessages = append(openAIMessages, openAIMessage)
			}
		}
	}

	options := convmeta.OptionsOf(info)
	// 本地补丁（LOCAL_PATCHES P-4.13）：think 标签历史回传的模型门控。宿主原
	// shouldExtractThinkTaggedClaudeHistory 用 hasDeepSeekModelName(model, info)
	// ——请求名、origin 名与上游名任一命中即拆，判定面比 opaque signature 豁免
	// 宽，故宿主经独立钩子注入；单名钩子 IsDeepSeekModel 保持上游既有语义，
	// standalone 调用方只设它时行为不变。
	extractThinkTaggedHistory := options.ShouldExtractThinkTaggedHistory(claudeRequest.Model) ||
		options.IsDeepSeekModelName(claudeRequest.Model)
	// 本地补丁（LOCAL_PATCHES P-4.12）：DeepSeek 空 thinking 块保留的模型门控。
	retainEmptyReasoning := options.ShouldRetainEmptyReasoning(claudeRequest.Model)

	type unnamedToolResult struct {
		index int
		id    string
	}
	toolNames := make(map[string]string)
	var unnamedToolResults []unnamedToolResult
	for messageIndex, claudeMessage := range claudeRequest.Messages {
		// 本地补丁（LOCAL_PATCHES P-4.17）：基线 role 白名单。Claude Code 会在
		// messages 内嵌 role=system 的提醒消息（原样保留），其余未知 role 报错，
		// 不静默当 user。
		switch claudeMessage.Role {
		case "user", "assistant", "system":
		default:
			return nil, fmt.Errorf("Claude messages[%d] role %q is not supported", messageIndex, claudeMessage.Role)
		}
		if claudeMessage.Role == "system" {
			systemMessage := dto.Message{Role: "system"}
			if claudeMessage.IsStringContent() {
				systemMessage.SetStringContent(claudeMessage.GetStringContent())
			} else {
				content, err := claudeMessage.ParseContent()
				if err != nil {
					return nil, err
				}
				var systemBuilder strings.Builder
				for contentIndex, mediaMsg := range content {
					if mediaMsg.Type != "" && mediaMsg.Type != "text" && mediaMsg.Type != "input_text" {
						return nil, fmt.Errorf("Claude messages[%d].content[%d] type %q cannot be represented in an OpenAI Chat Completions system message", messageIndex, contentIndex, mediaMsg.Type)
					}
					systemBuilder.WriteString(mediaMsg.GetText())
				}
				systemMessage.SetStringContent(systemBuilder.String())
			}
			openAIMessages = append(openAIMessages, systemMessage)
			continue
		}

		openAIMessage := dto.Message{
			Role: claudeMessage.Role,
		}
		if claudeMessage.IsStringContent() {
			// 本地补丁（LOCAL_PATCHES P-4.13）：字符串正文的 think 标签历史拆分。
			contentText := claudeMessage.GetStringContent()
			if claudeMessage.Role == "assistant" && extractThinkTaggedHistory {
				visibleText, reasoningTexts, hasTaggedReasoning := splitThinkTaggedText(contentText)
				if hasTaggedReasoning {
					var reasoningBuilder strings.Builder
					for _, reasoningText := range reasoningTexts {
						appendTrimmedReasoningText(&reasoningBuilder, reasoningText)
					}
					if reasoningBuilder.Len() > 0 {
						reasoningText := reasoningBuilder.String()
						openAIMessage.ReasoningContent = &reasoningText
					}
					openAIMessage.SetStringContent(visibleText)
				} else {
					openAIMessage.SetStringContent(contentText)
				}
			} else {
				openAIMessage.SetStringContent(contentText)
			}
			if len(openAIMessage.ParseContent()) > 0 || openAIMessage.GetReasoningContent() != "" {
				openAIMessages = append(openAIMessages, openAIMessage)
			}
			continue
		}

		content, err := claudeMessage.ParseContent()
		if err != nil {
			return nil, err
		}
		var toolCalls []dto.ToolCallRequest
		var reasoningBuilder strings.Builder
		mediaMessages := make([]dto.MediaContent, 0, len(content))
		// 本地补丁（LOCAL_PATCHES P-4.15）：tool_result 里拆出的图片媒体不随
		// 每条 tool_result 各自 flush（那样会插进 tool 消息序列、破坏连续性），
		// 而是攒到本条 Claude 消息的收尾 flush 时拼在后续文本之前。
		var toolResultMedia []dto.MediaContent
		// 本地补丁（LOCAL_PATCHES P-4.13）：think 标签边界的可见文本拼接状态
		// （基线 previousText/previousTextWasThinkStripped 语义）。
		previousText := ""
		previousTextWasThinkStripped := false
		// 本地补丁（LOCAL_PATCHES P-4.12）：空 thinking 块参与 DeepSeek 空
		// reasoning 保留判定。
		emptyThinkingBlock := false

		// 本地补丁（LOCAL_PATCHES P-4.15）：tool_result 之前必须先收口已累积的
		// 文本（基线 flushMessage：OpenAI 要求 tool 消息紧跟 assistant 轮，文本
		// 不能排到 tool 消息之后）。tool_result 自身拆出的图片媒体例外：它们
		// 只在整条消息收尾时随最终 user 消息发出，保证并行 tool 消息连续。
		flushMessage := func(includeToolResultMedia bool) error {
			if reasoningBuilder.Len() > 0 {
				reasoningText := reasoningBuilder.String()
				openAIMessage.ReasoningContent = &reasoningText
			} else if retainEmptyReasoning &&
				(len(toolCalls) > 0 || (emptyThinkingBlock && len(openAIRequest.Tools) > 0)) {
				// DeepSeek thinking 模式要求带 tool_calls 的历史 assistant 轮
				// 必须回传 reasoning_content 键（省略或 null 均被 400 拒绝）；
				// 空串是唯一不虚构推理内容的忠实表示。
				emptyThinking := ""
				openAIMessage.ReasoningContent = &emptyThinking
			}
			if len(toolCalls) > 0 {
				openAIMessage.SetToolCalls(toolCalls)
			}
			flushMedia := mediaMessages
			if includeToolResultMedia && len(toolResultMedia) > 0 {
				flushMedia = make([]dto.MediaContent, 0, len(toolResultMedia)+len(mediaMessages))
				flushMedia = append(flushMedia, toolResultMedia...)
				flushMedia = append(flushMedia, mediaMessages...)
			}
			// 本地补丁（LOCAL_PATCHES P-4.10，裁定=保留本地语义）：assistant
			// 消息同时携带 text 与 tool_use 时，上游形态会把 text 静默丢弃
			// （content 为 null）。本地语义：全 text 时并入字符串 content 与
			// tool_calls 并存；出现非 text 块时显式报错，不静默降级。无 media
			// 但有 tool_calls 或 reasoning 时，content 显式置空串。
			if len(flushMedia) > 0 {
				if len(toolCalls) > 0 {
					for contentIndex, mediaMessage := range flushMedia {
						if mediaMessage.Type != dto.ContentTypeText {
							return fmt.Errorf(
								"Claude assistant content[%d] type %q cannot be represented alongside tool_use in OpenAI Chat Completions",
								contentIndex, mediaMessage.Type)
						}
					}
					if textContent := openAITextContentFromMediaMessages(flushMedia); textContent != "" {
						openAIMessage.SetStringContent(textContent)
					}
				} else {
					openAIMessage.SetMediaContent(flushMedia)
				}
			} else if len(toolCalls) > 0 || openAIMessage.GetReasoningContent() != "" {
				openAIMessage.SetStringContent("")
			}
			if len(openAIMessage.ParseContent()) > 0 || len(openAIMessage.ToolCalls) > 0 || openAIMessage.GetReasoningContent() != "" {
				openAIMessages = append(openAIMessages, openAIMessage)
			}
			openAIMessage = dto.Message{Role: claudeMessage.Role}
			toolCalls = nil
			mediaMessages = nil
			if includeToolResultMedia {
				toolResultMedia = nil
			}
			reasoningBuilder.Reset()
			emptyThinkingBlock = false
			previousText = ""
			previousTextWasThinkStripped = false
			return nil
		}

		for contentIndex, mediaMsg := range content {
			if _, exists := toolNames[mediaMsg.Id]; !exists {
				toolNames[mediaMsg.Id] = mediaMsg.Name
			}
			switch mediaMsg.Type {
			case "text", "input_text":
				text := mediaMsg.GetText()
				textWasThinkStripped := false
				if claudeMessage.Role == "assistant" && extractThinkTaggedHistory {
					visibleText, reasoningTexts, hasTaggedReasoning := splitThinkTaggedText(text)
					if hasTaggedReasoning {
						for _, reasoningText := range reasoningTexts {
							appendTrimmedReasoningText(&reasoningBuilder, reasoningText)
						}
						text = visibleText
						textWasThinkStripped = true
					}
				}
				if textWasThinkStripped && text == "" {
					if previousText != "" {
						previousTextWasThinkStripped = true
					}
					continue
				}
				if previousText != "" && (previousTextWasThinkStripped || textWasThinkStripped) &&
					needsVisibleTextBoundarySpace(previousText, text) {
					text = " " + text
				}
				message := dto.MediaContent{
					Type:         dto.ContentTypeText,
					Text:         text,
					CacheControl: mediaMsg.CacheControl,
				}
				mediaMessages = append(mediaMessages, message)
				previousText = text
				previousTextWasThinkStripped = textWasThinkStripped
			case "image":
				// 本地补丁（LOCAL_PATCHES P-4.20，9.2 #2/#4 裁定=保留本地严格性）：
				// 上游形态不判 source、不按 source.type 分派——缺 source 时
				// nil 解引用 panic，url 型 source 会被拼成
				// data:<mime>;base64,%!s(<nil>)。恢复基线的显式报错与分派。
				if mediaMsg.Source == nil {
					return nil, fmt.Errorf("Claude image block at messages[%d].content[%d] is missing source", messageIndex, contentIndex)
				}
				var mediaMessage dto.MediaContent
				switch strings.ToLower(strings.TrimSpace(mediaMsg.Source.Type)) {
				case "base64":
					data, ok := mediaMsg.Source.Data.(string)
					if !ok {
						return nil, fmt.Errorf("Claude image block at messages[%d].content[%d] data must be a string", messageIndex, contentIndex)
					}
					if strings.TrimSpace(mediaMsg.Source.MediaType) == "" || strings.TrimSpace(data) == "" {
						return nil, fmt.Errorf("Claude image block at messages[%d].content[%d] requires media_type and data", messageIndex, contentIndex)
					}
					if !strings.HasPrefix(strings.ToLower(mediaMsg.Source.MediaType), "image/") {
						return nil, fmt.Errorf("Claude image block at messages[%d].content[%d] has unsupported media_type %q", messageIndex, contentIndex, mediaMsg.Source.MediaType)
					}
					mediaMessage = dto.MediaContent{
						Type: dto.ContentTypeImageURL,
						ImageUrl: &dto.MessageImageUrl{
							Url:      fmt.Sprintf("data:%s;base64,%s", mediaMsg.Source.MediaType, data),
							MimeType: mediaMsg.Source.MediaType,
						},
					}
				case "url":
					if strings.TrimSpace(mediaMsg.Source.Url) == "" {
						return nil, fmt.Errorf("Claude image block at messages[%d].content[%d] requires url", messageIndex, contentIndex)
					}
					mediaMessage = dto.MediaContent{
						Type: dto.ContentTypeImageURL,
						ImageUrl: &dto.MessageImageUrl{
							Url:      mediaMsg.Source.Url,
							MimeType: mediaMsg.Source.MediaType,
						},
					}
				default:
					return nil, fmt.Errorf("Claude image block at messages[%d].content[%d] source type %q is not supported", messageIndex, contentIndex, mediaMsg.Source.Type)
				}
				mediaMessages = append(mediaMessages, mediaMessage)
			case "thinking":
				// 非 assistant 角色的 thinking 块静默跳过：它不是模型自己的推理。
				if claudeMessage.Role != "assistant" {
					break
				}
				if mediaMsg.Thinking != nil && *mediaMsg.Thinking != "" {
					appendReasoningText(&reasoningBuilder, *mediaMsg.Thinking)
					break
				}
				// 空 thinking 块上带 UUID 形态 signature 的，是 DeepSeek Anthropic
				// 兼容端点 display=omitted 的产物，不承载可恢复状态；DeepSeek
				// 按空块处理，其他渠道 fail-closed（判断由宿主注入）。
				if strings.TrimSpace(mediaMsg.Signature) != "" &&
					!options.IsDeepSeekModelName(claudeRequest.Model) {
					return nil, opaqueThinkingConversionError(messageIndex, contentIndex, "thinking")
				}
				emptyThinkingBlock = true
			case "redacted_thinking":
				if claudeMessage.Role != "assistant" {
					break
				}
				return nil, opaqueThinkingConversionError(messageIndex, contentIndex, "redacted_thinking")
			case "tool_use":
				// 本地补丁（LOCAL_PATCHES P-4.21，9.2 #6 裁定=保留本地严格性）：
				// 上游形态不校验 id/name，缺值产出空 id/name 的 tool_call。
				if strings.TrimSpace(mediaMsg.Id) == "" || strings.TrimSpace(mediaMsg.Name) == "" {
					return nil, fmt.Errorf("Claude tool_use at messages[%d].content[%d] requires id and name", messageIndex, contentIndex)
				}
				// 本地补丁（LOCAL_PATCHES P-4.16，裁定=保留本地语义）：nil input
				// 归一为 "{}"，与基线一致；不把 JSON null 交给上游。
				arguments := requestToJSONString(mediaMsg.Input)
				if arguments == "null" {
					arguments = "{}"
				}
				toolCall := dto.ToolCallRequest{
					ID:   mediaMsg.Id,
					Type: "function",
					Function: dto.FunctionRequest{
						Name:      mediaMsg.Name,
						Arguments: arguments,
					},
				}
				toolCalls = append(toolCalls, toolCall)
			case "tool_result":
				// 本地补丁（LOCAL_PATCHES P-4.22，9.2 #6 同族裁定=保留本地严格性）：
				// 上游形态不校验角色与 tool_use_id，名字解析失败时把 Name 置空。
				if claudeMessage.Role != "user" {
					return nil, fmt.Errorf("Claude tool_result at messages[%d].content[%d] must be in a user message", messageIndex, contentIndex)
				}
				if strings.TrimSpace(mediaMsg.ToolUseId) == "" {
					return nil, fmt.Errorf("Claude tool_result at messages[%d].content[%d] requires tool_use_id", messageIndex, contentIndex)
				}
				if err := flushMessage(false); err != nil {
					return nil, err
				}
				toolName := mediaMsg.Name
				if toolName == "" {
					unnamedToolResults = append(unnamedToolResults, unnamedToolResult{index: len(openAIMessages), id: mediaMsg.ToolUseId})
				}
				oaiToolMessage := dto.Message{
					Role:       "tool",
					Name:       &toolName,
					ToolCallId: mediaMsg.ToolUseId,
				}
				if mediaMsg.IsStringContent() {
					oaiToolMessage.SetStringContent(mediaMsg.GetStringContent())
				} else {
					toolContent, media := claudeToolResultToChat(mediaMsg.ParseMediaContent())
					oaiToolMessage.SetStringContent(toolContent)
					// A Chat tool message only carries text. Images from the tool result
					// join the user message this Claude message becomes, which lands right
					// after the tool batch and keeps the tool messages contiguous.
					toolResultMedia = append(toolResultMedia, media...)
				}
				openAIMessages = append(openAIMessages, oaiToolMessage)
			default:
				// 未知块类型显式报错，不静默丢弃（补丁 1）。
				return nil, fmt.Errorf(
					"Claude content block at messages[%d].content[%d] has unsupported type %q",
					messageIndex, contentIndex, mediaMsg.Type)
			}
		}
		if err := flushMessage(true); err != nil {
			return nil, err
		}
	}
	for _, result := range unnamedToolResults {
		toolName, known := toolNames[result.id]
		if !known || strings.TrimSpace(toolName) == "" {
			return nil, fmt.Errorf("Claude tool_result cannot resolve tool name for tool_use_id %q", result.id)
		}
		*openAIMessages[result.index].Name = toolName
	}

	openAIRequest.Messages = openAIMessages
	return &openAIRequest, nil
}

// claudeToolResultToChat maps a structured tool_result content array onto Chat Completions,
// where a tool message may only carry text. Text blocks stay on the tool message and image
// blocks come back in Chat shape for the caller to place on the following user message;
// stringifying them instead would hand base64 image data to the upstream text tokenizer.
// Arrays holding any other block type keep the historical stringified form so nothing is lost.
func claudeToolResultToChat(blocks []dto.ClaudeMediaMessage) (string, []dto.MediaContent) {
	texts := make([]string, 0, len(blocks))
	media := make([]dto.MediaContent, 0, len(blocks))
	for _, block := range blocks {
		switch {
		case block.Type == "text" || block.Type == "input_text":
			if text := block.GetText(); text != "" {
				texts = append(texts, text)
			}
		case block.Type == "image" && block.Source != nil:
			url := block.Source.Url
			if url == "" {
				url = fmt.Sprintf("data:%s;base64,%s", block.Source.MediaType, kitutil.Interface2String(block.Source.Data))
			}
			media = append(media, dto.MediaContent{Type: "image_url", ImageUrl: &dto.MessageImageUrl{Url: url}})
		default:
			return requestToJSONString(blocks), nil
		}
	}
	switch {
	case len(texts) == 0 && len(media) == 0:
		return requestToJSONString(blocks), nil
	case len(texts) == 0:
		// Upstreams reject empty tool content; the images ride on the following user message.
		return "[image]", media
	default:
		return strings.Join(texts, "\n"), media
	}
}

func requestToJSONString(v any) string {
	b, err := kitutil.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// openAITextContentFromMediaMessages 拼接 media 块里的纯文本（P-4.10 配套）。
func openAITextContentFromMediaMessages(messages []dto.MediaContent) string {
	var builder strings.Builder
	for _, message := range messages {
		if message.Type == "text" && message.Text != "" {
			builder.WriteString(message.Text)
		}
	}
	return builder.String()
}
