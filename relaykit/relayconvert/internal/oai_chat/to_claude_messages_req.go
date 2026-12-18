package oaichat

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/internal/convdiag"
	sharedclaude "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/claude"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
)

func OpenAIChatRequestToClaudeMessages(c context.Context, info convmeta.Meta, textRequest dto.GeneralOpenAIRequest) (*dto.ClaudeRequest, error) {
	// The Claude Messages API returns exactly one completion. Dropping n>1
	// silently answers a request for several choices with one and no notice.
	// Local patch (P-4.29): the host rejects it up front.
	if textRequest.N != nil && *textRequest.N > 1 {
		return nil, fmt.Errorf("n>1 is not supported by the Claude Messages API")
	}

	opts := convmeta.OptionsOf(info)
	// Tools, tool_choice and web_search_options are handled here for a direct
	// converter call. The Chat → Claude production pipeline extracts them first
	// (toolconv.ExtractRequest) and re-attaches them on the Claude request
	// (toolconv.AttachRequest), so the branches below are only reachable when a
	// chain hands the fields to this step; the toolconv tests pin the production
	// shape.
	claudeTools := make([]any, 0, len(textRequest.Tools))

	for _, tool := range textRequest.Tools {
		toolType := strings.TrimSpace(tool.Type)
		if toolType != "" && toolType != "function" {
			return nil, fmt.Errorf("tool type %q is not supported by Claude", tool.Type)
		}
		toolName := strings.TrimSpace(tool.Function.Name)
		if toolName == "" {
			return nil, errors.New("tool name is required")
		}
		inputSchema, err := sharedclaude.FunctionParametersToInputSchemaForTool(tool.Function.Parameters, toolName)
		if err != nil {
			return nil, err
		}
		claudeTools = append(claudeTools, &dto.Tool{
			Name:        toolName,
			Description: tool.Function.Description,
			InputSchema: inputSchema,
		})
	}

	if textRequest.WebSearchOptions != nil {
		webSearchTool := dto.ClaudeWebSearchTool{
			Type: "web_search_20250305",
			Name: "web_search",
		}

		if textRequest.WebSearchOptions.UserLocation != nil {
			anthropicUserLocation := &dto.ClaudeWebSearchUserLocation{
				Type: "approximate",
			}

			var userLocationMap map[string]any
			if err := kitutil.Unmarshal(textRequest.WebSearchOptions.UserLocation, &userLocationMap); err != nil {
				return nil, fmt.Errorf("web_search_options.user_location must be a JSON object: %w", err)
			}
			if approximateData, ok := userLocationMap["approximate"].(map[string]any); ok {
				if timezone, ok := approximateData["timezone"].(string); ok && timezone != "" {
					anthropicUserLocation.Timezone = timezone
				}
				if country, ok := approximateData["country"].(string); ok && country != "" {
					anthropicUserLocation.Country = country
				}
				if region, ok := approximateData["region"].(string); ok && region != "" {
					anthropicUserLocation.Region = region
				}
				if city, ok := approximateData["city"].(string); ok && city != "" {
					anthropicUserLocation.City = city
				}
			}

			webSearchTool.UserLocation = anthropicUserLocation
		}

		if size := textRequest.WebSearchOptions.SearchContextSize; size != "" {
			switch size {
			case "low":
				webSearchTool.MaxUses = claudeWebSearchMaxUsesLow
			case "medium":
				webSearchTool.MaxUses = claudeWebSearchMaxUsesMedium
			case "high":
				webSearchTool.MaxUses = claudeWebSearchMaxUsesHigh
			}
		}

		claudeTools = append(claudeTools, &webSearchTool)
	}

	claudeRequest := dto.ClaudeRequest{
		Model:         textRequest.Model,
		StopSequences: nil,
		Temperature:   textRequest.Temperature,
	}
	// Tools are only emitted when there is something to send: an empty list is
	// omitted instead of serialized as `"tools": []` (semantically identical to
	// the host's previous always-present empty list, and upstream's behaviour
	// for this branch).
	if len(claudeTools) > 0 {
		claudeRequest.Tools = claudeTools
	}
	if maxTokens := textRequest.GetMaxTokens(); maxTokens > 0 {
		claudeRequest.MaxTokens = kitutil.GetPointer(maxTokens)
	}
	if textRequest.TopP != nil {
		claudeRequest.TopP = kitutil.GetPointer(*textRequest.TopP)
	}
	if textRequest.TopK != nil {
		claudeRequest.TopK = kitutil.GetPointer(*textRequest.TopK)
	}
	if textRequest.IsStream(nil) {
		claudeRequest.Stream = kitutil.GetPointer(true)
	}

	if textRequest.ToolChoice != nil || textRequest.ParallelTooCalls != nil {
		claudeToolChoice, choiceErr := mapOpenAIToolChoice(textRequest.ToolChoice, textRequest.ParallelTooCalls)
		if choiceErr != nil {
			return nil, choiceErr
		}
		if claudeToolChoice != nil {
			claudeRequest.ToolChoice = claudeToolChoice
		}
	}

	sourceReasoning, diagnostics, err := reasoning.FromOpenAIChat(&textRequest)
	if err != nil {
		return nil, reasoning.AsClientError(err)
	}
	convdiag.Add(c, diagnostics...)
	if err := sharedclaude.ApplyReasoning(c, &claudeRequest, info, sourceReasoning, true); err != nil {
		return nil, reasoning.AsClientError(err)
	}
	if claudeRequest.MaxTokens == nil {
		if defaultMaxTokens, configured := opts.Claude.DefaultMaxTokensFor(claudeRequest.Model); configured {
			value := uint(defaultMaxTokens)
			claudeRequest.MaxTokens = &value
		}
	}

	if textRequest.Stop != nil {
		stopSequences, stopErr := claudeStopSequences(textRequest.Stop)
		if stopErr != nil {
			return nil, stopErr
		}
		claudeRequest.StopSequences = stopSequences
	}

	formatMessages := make([]dto.Message, 0, len(textRequest.Messages))
	lastMessage := dto.Message{
		Role: "tool",
	}
	for i, message := range textRequest.Messages {
		if _, err := message.ParseToolCallsStrict(); err != nil {
			return nil, fmt.Errorf("messages[%d]: %w", i, err)
		}
		switch message.Role {
		case "":
			message.Role = "user"
		case "function":
			message.Role = "tool"
		case "system", "developer":
			// Upstream routes developer messages to system; the host's system
			// branch treated the two roles identically.
			message.Role = "system"
		case "user", "assistant", "tool":
		default:
			return nil, fmt.Errorf("message role %q is not supported by Claude", message.Role)
		}
		fmtMessage := dto.Message{
			Role:             message.Role,
			Content:          message.Content,
			ReasoningContent: message.ReasoningContent,
			ThinkingContent:  message.ThinkingContent,
			Reasoning:        message.Reasoning,
		}
		if message.Role == "tool" {
			fmtMessage.ToolCallId = message.ToolCallId
		}
		if message.Role == "assistant" && hasNonEmptyToolCalls(message) {
			fmtMessage.ToolCalls = message.ToolCalls
		}
		hasReasoningOrToolCalls := fmtMessage.Role == "assistant" &&
			(fmtMessage.GetReasoningContent() != "" || hasNonEmptyToolCalls(fmtMessage))
		lastHasReasoningOrToolCalls := lastMessage.Role == "assistant" &&
			(lastMessage.GetReasoningContent() != "" || hasNonEmptyToolCalls(lastMessage))
		if lastMessage.Role == message.Role &&
			lastMessage.Role != "tool" &&
			!hasReasoningOrToolCalls &&
			!lastHasReasoningOrToolCalls &&
			lastMessage.IsStringContent() && message.IsStringContent() {
			// Join without trimming anything: the previous implementation
			// trimmed quote characters around the joined string, which ate
			// quotes that were part of the text.
			fmtMessage.SetStringContent(fmt.Sprintf("%s %s", lastMessage.StringContent(), message.StringContent()))
			formatMessages = formatMessages[:len(formatMessages)-1]
		}
		if (fmtMessage.Content == nil || (fmtMessage.IsStringContent() && fmtMessage.StringContent() == "")) &&
			!hasReasoningOrToolCalls {
			fmtMessage.SetStringContent("...")
		}
		formatMessages = append(formatMessages, fmtMessage)
		lastMessage = fmtMessage
	}

	claudeMessages := make([]dto.ClaudeMessage, 0, len(formatMessages))
	isFirstMessage := true
	var systemMessages []dto.ClaudeMediaMessage
	placeholderUserMessage := dto.ClaudeMessage{
		Role: "user",
		Content: []dto.ClaudeMediaMessage{
			{
				Type: "text",
				Text: kitutil.GetPointer[string]("..."),
			},
		},
	}

	for _, message := range formatMessages {
		if message.Role == "system" {
			// Claude system blocks are text-only. Do not silently drop media
			// or unknown block types.
			if message.IsStringContent() {
				if text := message.StringContent(); text != "" {
					systemMessages = append(systemMessages, dto.ClaudeMediaMessage{
						Type: "text",
						Text: kitutil.GetPointer[string](text),
					})
				}
			} else {
				content, err := message.ParseContentStrict()
				if err != nil {
					return nil, fmt.Errorf("Claude system content: %w", err)
				}
				for _, ctx := range content {
					if ctx.Type != dto.ContentTypeText {
						return nil, fmt.Errorf("Claude system content type %q is not supported", ctx.Type)
					}
					if ctx.Text != "" {
						systemMessages = append(systemMessages, dto.ClaudeMediaMessage{
							Type:         "text",
							Text:         kitutil.GetPointer[string](ctx.Text),
							CacheControl: ctx.CacheControl,
						})
					}
				}
			}
			continue
		}

		if isFirstMessage {
			isFirstMessage = false
			if message.Role != "user" {
				// The Messages API requires the first message to be from the
				// user; a leading assistant/tool turn gets a placeholder.
				claudeMessages = append(claudeMessages, placeholderUserMessage)
			}
		}

		claudeMessage := dto.ClaudeMessage{
			Role: message.Role,
		}
		hasAssistantReasoning := message.Role == "assistant" && message.GetReasoningContent() != ""
		if message.Role == "tool" {
			if strings.TrimSpace(message.ToolCallId) == "" {
				return nil, errors.New("tool message requires tool_call_id")
			}
			if len(claudeMessages) > 0 && claudeMessages[len(claudeMessages)-1].Role == "user" {
				lastClaudeMessage := claudeMessages[len(claudeMessages)-1]
				lastContent, err := claudeUserContentBlocks(lastClaudeMessage.Content)
				if err != nil {
					return nil, fmt.Errorf("cannot append tool result to previous user message: %w", err)
				}
				lastClaudeMessage.Content = append(lastContent, dto.ClaudeMediaMessage{
					Type:      "tool_result",
					ToolUseId: message.ToolCallId,
					Content:   message.Content,
				})
				claudeMessages[len(claudeMessages)-1] = lastClaudeMessage
				continue
			}

			claudeMessage.Role = "user"
			claudeMessage.Content = []dto.ClaudeMediaMessage{
				{
					Type:      "tool_result",
					ToolUseId: message.ToolCallId,
					Content:   message.Content,
				},
			}
		} else if message.IsStringContent() && !hasNonEmptyToolCalls(message) && !hasAssistantReasoning {
			text := message.StringContent()
			if text == "" {
				text = "..."
			}
			claudeMessage.Content = text
		} else {
			claudeMediaMessages := make([]dto.ClaudeMediaMessage, 0)
			if message.Role == "assistant" {
				if reasoningContent := message.GetReasoningContent(); reasoningContent != "" {
					// The OpenAI protocol carries no thinking signature: this
					// path has already lost the original signature, so the
					// conversion emits an unsigned block and never fabricates
					// one. An upstream that insists on signatures rejects the
					// request (fail-closed) instead of the gateway pretending
					// the history was complete.
					claudeMediaMessages = append(claudeMediaMessages, dto.ClaudeMediaMessage{
						Type:     "thinking",
						Thinking: kitutil.GetPointer[string](reasoningContent),
					})
				} else if hasNonEmptyToolCalls(message) && opts.IsDeepSeekModel != nil && opts.IsDeepSeekModel(textRequest.Model) {
					// OpenAI clients that send tool calls carry no reasoning,
					// while DeepSeek's Anthropic endpoint requires a thinking
					// block on tool_use turns. Supply an empty block without
					// fabricating any reasoning text.
					claudeMediaMessages = append(claudeMediaMessages, dto.ClaudeMediaMessage{
						Type:     "thinking",
						Thinking: kitutil.GetPointer[string](""),
					})
				}
			}
			content, err := message.ParseContentStrict()
			if err != nil {
				return nil, fmt.Errorf("Claude message content: %w", err)
			}
			for _, mediaMessage := range content {
				claudeBlock, handled, err := claudeMediaMessageFromContent(c, mediaMessage)
				if err != nil {
					return nil, err
				}
				if handled && claudeBlock != nil {
					claudeMediaMessages = append(claudeMediaMessages, *claudeBlock)
				}
			}

			if toolCalls, err := message.ParseToolCallsStrict(); err != nil {
				return nil, fmt.Errorf("Claude message tool_calls: %w", err)
			} else if len(toolCalls) > 0 {
				for _, toolCall := range toolCalls {
					if strings.TrimSpace(toolCall.ID) == "" || strings.TrimSpace(toolCall.Function.Name) == "" {
						return nil, errors.New("tool call requires id and function name")
					}
					if strings.TrimSpace(toolCall.Type) != "" && toolCall.Type != "function" {
						return nil, fmt.Errorf("tool call type %q is not supported by Claude", toolCall.Type)
					}
					inputObj := make(map[string]any)
					arguments := strings.TrimSpace(toolCall.Function.Arguments)
					if arguments != "" {
						if err := kitutil.Unmarshal([]byte(arguments), &inputObj); err != nil {
							return nil, fmt.Errorf("invalid arguments for function %s: %w", toolCall.Function.Name, err)
						}
					}
					claudeMediaMessages = append(claudeMediaMessages, dto.ClaudeMediaMessage{
						Type:  "tool_use",
						Id:    toolCall.ID,
						Name:  toolCall.Function.Name,
						Input: inputObj,
					})
				}
			}
			claudeMessage.Content = claudeMediaMessages
		}
		claudeMessages = append(claudeMessages, claudeMessage)
	}
	if len(claudeMessages) == 0 && len(systemMessages) > 0 {
		claudeMessages = append(claudeMessages, placeholderUserMessage)
	}

	if len(systemMessages) > 0 {
		claudeRequest.System = systemMessages
	}

	// response_format lands in the same output_config object the reasoning
	// effort uses, so it is merged after ApplyReasoning has written effort.
	if textRequest.ResponseFormat != nil {
		claudeFormat, formatErr := claudeOutputFormatFromResponseFormat(textRequest.ResponseFormat)
		if formatErr != nil {
			return nil, formatErr
		}
		mergedConfig, mergeErr := mergeClaudeOutputConfig(claudeRequest.OutputConfig, claudeFormat)
		if mergeErr != nil {
			return nil, mergeErr
		}
		claudeRequest.OutputConfig = mergedConfig
	}

	claudeRequest.Prompt = ""
	claudeRequest.Messages = claudeMessages
	// Checked last so every injection path (default hook, thinking adapter
	// floor) has had its chance to satisfy the required field.
	if claudeRequest.MaxTokens == nil {
		return nil, sharedclaude.ErrMissingMaxTokens
	}
	return &claudeRequest, nil
}
