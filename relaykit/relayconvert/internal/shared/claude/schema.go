package claude

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
)

// FunctionParametersToInputSchema returns function parameters as DeepSeek-V4.1-Flash-1214
// input_schema JSON document.
//
// This is a local patch: upstream fills missing type/properties silently and
// forwards a non-string type unchanged, which turns an invalid tool schema into
// a silently degraded `{"type":"object","properties":{}}` request. The host
// rejects such input instead (fail-closed), and it must also preserve the
// client's property declaration order: structured output fills fields in the
// order the schema declares them, so re-encoding through a map would change
// model behaviour.
//
// Rules (ported from the host's normalizeClaudeInputSchema):
//   - nil parameters become `{"type":"object"}`.
//   - Anything that is not a JSON object is an error.
//   - A missing `type` is injected at the head of the document, preserving the
//     original byte order of the rest.
//   - A present `type` must be the string "object"; a duplicated top-level
//     `type` key is ambiguous and rejected.
func FunctionParametersToInputSchema(parameters any) (json.RawMessage, error) {
	return FunctionParametersToInputSchemaForTool(parameters, "")
}

// FunctionParametersToInputSchemaForTool is FunctionParametersToInputSchema
// with the tool name included in error messages so the failing declaration can
// be located in a large tool list.
func FunctionParametersToInputSchemaForTool(parameters any, toolName string) (json.RawMessage, error) {
	if parameters == nil {
		return json.RawMessage(`{"type":"object"}`), nil
	}

	var raw json.RawMessage
	switch typed := parameters.(type) {
	case json.RawMessage:
		raw = typed
	case []byte:
		raw = typed
	default:
		encoded, err := kitutil.Marshal(parameters)
		if err != nil {
			return nil, schemaWrap(toolName, "must be a JSON object", err)
		}
		raw = encoded
	}

	if kitutil.GetJsonType(raw) != "object" {
		return nil, schemaErrorf(toolName, "must be a JSON object")
	}

	var probe struct {
		Type json.RawMessage `json:"type"`
	}
	if err := kitutil.Unmarshal(raw, &probe); err != nil {
		return nil, schemaWrap(toolName, "must be a JSON object", err)
	}
	duplicates, err := countTopLevelKey(raw, "type")
	if err != nil {
		return nil, schemaWrap(toolName, "must be a JSON object", err)
	}
	if duplicates > 1 {
		return nil, schemaErrorf(toolName, "parameters.type must appear exactly once")
	}
	if len(probe.Type) == 0 {
		return injectSchemaObjectType(raw, toolName)
	}
	if kitutil.GetJsonType(probe.Type) != "string" {
		return nil, schemaErrorf(toolName, "parameters.type must be a string, got %s", kitutil.GetJsonType(probe.Type))
	}
	var typeName string
	if err := kitutil.Unmarshal(probe.Type, &typeName); err != nil {
		return nil, schemaWrap(toolName, "parameters.type must be a string", err)
	}
	if typeName != "object" {
		return nil, schemaErrorf(toolName, `parameters.type must be "object", got %q`, typeName)
	}
	return raw, nil
}

func schemaErrorf(toolName string, format string, args ...any) error {
	message := fmt.Sprintf(format, args...)
	if strings.TrimSpace(toolName) == "" {
		return errors.New("tool parameters " + message)
	}
	return fmt.Errorf("tool %s parameters %s", toolName, message)
}

func schemaWrap(toolName string, message string, err error) error {
	if strings.TrimSpace(toolName) == "" {
		return fmt.Errorf("tool parameters %s: %w", message, err)
	}
	return fmt.Errorf("tool %s parameters %s: %w", toolName, message, err)
} // countTopLevelKey counts occurrences of key at the top level of a JSON object.
// A duplicated key makes the document ambiguous (parsers disagree on first or
// last wins), so the injection path below must be able to detect it.
func countTopLevelKey(raw json.RawMessage, key string) (int, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	token, err := decoder.Token()
	if err != nil {
		return 0, err
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return 0, errors.New("schema must be a JSON object")
	}
	count := 0
	depth := 0
	for decoder.More() || depth > 0 {
		token, err := decoder.Token()
		if err != nil {
			return 0, err
		}
		switch value := token.(type) {
		case json.Delim:
			if value == '{' || value == '[' {
				depth++
			} else {
				depth--
			}
		case string:
			if depth == 0 && value == key {
				count++
				// Skip the value so same-named keys inside it are not counted.
				var skip json.RawMessage
				if err := decoder.Decode(&skip); err != nil {
					return 0, err
				}
			}
		}
	}
	return count, nil
}

// injectSchemaObjectType prepends "type":"object" while keeping the original
// byte order of the rest of the document. Re-encoding through a map would drop
// the property declaration order; the caller has already established that the
// document has no type key, so the result cannot contain a duplicate.
func injectSchemaObjectType(raw json.RawMessage, toolName string) (json.RawMessage, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "{}" {
		return json.RawMessage(`{"type":"object"}`), nil
	}
	if !strings.HasPrefix(trimmed, "{") || !strings.HasSuffix(trimmed, "}") {
		return nil, schemaErrorf(toolName, "must be a JSON object")
	}
	body := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
	if body == "" {
		return json.RawMessage(`{"type":"object"}`), nil
	}
	return json.RawMessage(`{"type":"object",` + body + `}`), nil
}
