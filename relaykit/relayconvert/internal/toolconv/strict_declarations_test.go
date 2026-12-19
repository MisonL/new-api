package toolconv

import (
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/require"
)

// TestExtractGeminiRequestRejectsMalformedFunctionDeclarations keeps tool
// declarations fail-closed: a malformed functionDeclarations payload must not
// be dropped as if the request carried no tools at all.
func TestExtractGeminiRequestRejectsMalformedFunctionDeclarations(t *testing.T) {
	for _, tools := range []string{
		`[{"functionDeclarations":"not-an-array"}]`,
		`[{"functionDeclarations":["not-an-object"]}]`,
	} {
		request := &dto.GeminiChatRequest{Tools: json.RawMessage(tools)}
		_, _, err := ExtractRequest(types.RelayFormatGemini, request)
		require.Error(t, err, "tools %s", tools)
		require.Contains(t, err.Error(), "functionDeclarations")
	}
}

// TestAttachGeminiRequestOmitsEmptyParameters keeps a tool without a
// parameter schema free of a "parameters": null member, which strict
// upstreams reject.
func TestAttachGeminiRequestOmitsEmptyParameters(t *testing.T) {
	set := Set{
		Source: types.RelayFormatOpenAI,
		Definitions: []Definition{{
			Kind:      KindFunction,
			Execution: ExecutionClient,
			Function:  &Function{Name: "ping"},
		}},
	}
	value, _, err := AttachRequest(types.RelayFormatGemini, &dto.GeminiChatRequest{}, set, &convmeta.Options{})
	require.NoError(t, err)
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "\"parameters\":null")
}
