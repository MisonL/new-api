package oaichat

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	sharedclaude "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/shared/claude"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
)

// This file carries the request-side rules the host converter enforced and
// upstream's OpenAI→Claude request conversion did not. They are local patches:
// see LOCAL_PATCHES.md (P-4.29 … P-4.33). Every rule here is fail-closed — an
// input the gateway cannot represent faithfully is a conversion error, never a
// silently dropped constraint.

// Claude's hosted web-search tool caps the number of searches; the OpenAI
// `web_search_options.search_context_size` vocabulary is the only signal the
// client gives, so it is mapped onto max_uses instead of being dropped. The
// production Chat → Claude pipeline extracts web_search_options before this
// step, so the same derivation also lives on the attach side
// (toolconv.claudeMaxUsesFromSearchContextSize, P-4.39).
const (
	claudeWebSearchMaxUsesLow    = 1
	claudeWebSearchMaxUsesMedium = 5
	claudeWebSearchMaxUsesHigh   = 10
)

// hasNonEmptyToolCalls reports whether a message actually carries tool calls.
// `tool_calls: []` must read as "no tool calls": treating an empty array as a
// tool turn suppresses message merging and forces the block form, which changes
// what the upstream sees for a plain assistant answer.
func hasNonEmptyToolCalls(message dto.Message) bool {
	toolCalls, err := message.ParseToolCallsStrict()
	return err == nil && len(toolCalls) > 0
}

// claudeStopSequences converts the OpenAI `stop` union. A non-string element is
// an error: upstream's unchecked assertion panicked on `stop: [42]`, and a
// silently truncated list would drop a stop sequence the client asked for.
func claudeStopSequences(stop any) ([]string, error) {
	switch value := stop.(type) {
	case string:
		return []string{value}, nil
	case []string:
		return append([]string(nil), value...), nil
	case []any:
		stopSequences := make([]string, 0, len(value))
		for index, item := range value {
			text, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("stop[%d] must be a string", index)
			}
			stopSequences = append(stopSequences, text)
		}
		return stopSequences, nil
	default:
		return nil, errors.New("stop must be a string or an array of strings")
	}
}

// mapOpenAIToolChoice is the fail-closed variant of sharedclaude's mapper: an
// unrecognised `tool_choice` is reported instead of being dropped, because a
// client that asked for `required` must not silently get `auto`. It is an
// independent implementation — sharedclaude.MapOpenAIToolChoice serves the
// oai_responses converter and does not call this one, nor vice versa.
func mapOpenAIToolChoice(toolChoice any, parallelToolCalls *bool) (*dto.ClaudeToolChoice, error) {
	var claudeToolChoice *dto.ClaudeToolChoice

	if toolChoiceStr, ok := toolChoice.(string); ok {
		switch strings.TrimSpace(toolChoiceStr) {
		case "auto":
			claudeToolChoice = &dto.ClaudeToolChoice{Type: "auto"}
		case "required":
			claudeToolChoice = &dto.ClaudeToolChoice{Type: "any"}
		case "none":
			claudeToolChoice = &dto.ClaudeToolChoice{Type: "none"}
		default:
			return nil, fmt.Errorf("tool_choice %q is not supported by Claude", toolChoiceStr)
		}
	} else if toolChoiceMap, ok := toolChoice.(map[string]any); ok {
		if rawType, exists := toolChoiceMap["type"]; exists &&
			strings.TrimSpace(kitutil.Interface2String(rawType)) != "function" {
			return nil, fmt.Errorf("tool_choice type %q is not supported by Claude", rawType)
		}
		function, ok := toolChoiceMap["function"].(map[string]any)
		if !ok {
			return nil, errors.New("tool_choice function object is required")
		}
		toolName := strings.TrimSpace(kitutil.Interface2String(function["name"]))
		if toolName == "" {
			return nil, errors.New("tool_choice function name is required")
		}
		claudeToolChoice = &dto.ClaudeToolChoice{Type: "tool", Name: toolName}
	} else if toolChoice != nil {
		return nil, fmt.Errorf("tool_choice type %T is not supported by Claude", toolChoice)
	}

	if parallelToolCalls != nil {
		if claudeToolChoice == nil {
			claudeToolChoice = &dto.ClaudeToolChoice{Type: "auto"}
		}
		// tool_choice.type=none takes no extra fields, and parallel_tool_calls
		// is meaningless once tools are disabled.
		if claudeToolChoice.Type != "none" {
			claudeToolChoice.DisableParallelToolUse = !*parallelToolCalls
		}
	}

	return claudeToolChoice, nil
}

// claudeUserContentBlocks normalises the content of the user message a tool
// result is appended to. Anything other than the shapes the converter itself
// produces is an error, so a malformed history never loses a tool result.
func claudeUserContentBlocks(content any) ([]dto.ClaudeMediaMessage, error) {
	switch value := content.(type) {
	case nil:
		return make([]dto.ClaudeMediaMessage, 0), nil
	case string:
		return []dto.ClaudeMediaMessage{{
			Type: "text",
			Text: kitutil.GetPointer(value),
		}}, nil
	case []dto.ClaudeMediaMessage:
		return append([]dto.ClaudeMediaMessage(nil), value...), nil
	case []any:
		blocks, err := kitutil.Any2Type[[]dto.ClaudeMediaMessage](value)
		if err != nil {
			return nil, err
		}
		return blocks, nil
	default:
		return nil, fmt.Errorf("unsupported content type %T", content)
	}
}

// claudeOutputFormatFromResponseFormat maps an OpenAI response_format onto
// Claude's output_config.format, whose schema is the raw JSON Schema. Claude has
// no OpenAI-style name/strict envelope, so the wrapper is unwrapped rather than
// forwarded, and a `text` format adds no constraint at all. An unrecognised
// type is an error: dropping it would answer a structured-output request with
// free-form prose and no indication why.
func claudeOutputFormatFromResponseFormat(format *dto.ResponseFormat) (map[string]any, error) {
	if format == nil {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSpace(format.Type)) {
	case "", "text":
		return nil, nil
	case "json_object":
		// Claude has no schema-free JSON mode, so accept any JSON object.
		return map[string]any{
			"type":   "json_schema",
			"schema": map[string]any{"type": "object"},
		}, nil
	case "json_schema":
		if len(format.JsonSchema) == 0 {
			return nil, errors.New("response_format.json_schema is required")
		}
		var wrapper dto.FormatJsonSchema
		if err := kitutil.Unmarshal(format.JsonSchema, &wrapper); err != nil {
			return nil, fmt.Errorf("response_format.json_schema is invalid: %w", err)
		}
		schema, err := sharedclaude.FunctionParametersToInputSchemaForTool(wrapper.Schema, "response_format.json_schema")
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"type":   "json_schema",
			"schema": schema,
		}, nil
	default:
		return nil, fmt.Errorf("response_format.type %q is not supported by Claude", format.Type)
	}
}

// mergeClaudeOutputConfig folds the format into the output_config the reasoning
// renderer already wrote, so effort and format coexist instead of one clobbering
// the other.
func mergeClaudeOutputConfig(existing []byte, format map[string]any) ([]byte, error) {
	if format == nil {
		return existing, nil
	}
	merged := map[string]any{}
	if len(existing) > 0 {
		if err := kitutil.Unmarshal(existing, &merged); err != nil {
			return nil, fmt.Errorf("output_config is invalid: %w", err)
		}
		if merged == nil {
			merged = map[string]any{}
		}
	}
	merged["format"] = format
	encoded, err := kitutil.Marshal(merged)
	if err != nil {
		return nil, err
	}
	return encoded, nil
}
