package claude

import (
	"encoding/json"

	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
)

// FunctionParametersToInputSchema returns function parameters as a Claude
// input_schema JSON document, adding type and properties when they are
// missing or null. The result is json.RawMessage because Tool.InputSchema is
// declared as json.RawMessage on the local side to keep the client's
// property declaration order (see LOCAL_PATCHES.md).
func FunctionParametersToInputSchema(parameters any) json.RawMessage {
	params, _ := parameters.(map[string]any)
	schema := make(map[string]any, len(params)+2)
	for key, value := range params {
		schema[key] = value
	}
	if schema["type"] == nil {
		schema["type"] = "object"
	}
	if schema["properties"] == nil {
		schema["properties"] = map[string]any{}
	}
	encoded, _ := kitutil.Marshal(schema)
	return encoded
}
