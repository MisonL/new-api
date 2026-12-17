package controller

import (
	"net/http"
	"testing"

	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/require"
)

// TestRelayUnknownChannelTypeFailsClosed pins the fail-closed contract for F4:
// a channel row whose type is not a registered channel type must never be
// relayed through the OpenAI fallback. The request fails explicitly with
// invalid_api_type and no upstream is contacted.
func TestRelayUnknownChannelTypeFailsClosed(t *testing.T) {
	db := setupChannelControllerTestDB(t)
	disableResponsesProtocolConversionPolicy(t)
	configureEndpointProtocolRelay(t)
	seedProtocolGateBilling(t, db)

	unknown := seedProtocolGateChannelAtPriority(t, db, 6801, 999, 10, "")
	ctx, recorder := newProtocolGateRelayContext(t, "/v1/embeddings", protocolGateEmbeddingBody(), unknown, relayconstant.RelayModeEmbeddings)
	Relay(ctx, types.RelayFormatEmbedding)

	require.Equal(t, http.StatusInternalServerError, recorder.Code)
	require.Contains(t, recorder.Body.String(), "invalid api type")
	require.Contains(t, recorder.Body.String(), string(types.ErrorCodeInvalidApiType))
	require.Equal(t, []string{"6801"}, ctx.GetStringSlice("use_channel"))
}
