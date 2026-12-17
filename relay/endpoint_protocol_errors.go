package relay

import (
	"errors"
	"net/http"

	relaychannel "github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/relaykit/types"
)

// IsEndpointProtocolUnsupported reports whether a conversion error means the
// selected channel protocol cannot serve the requested endpoint at all.
// Two sentinels coexist on purpose: relay/channel.ErrEndpointProtocolUnsupported
// for the endpoint conversions and service.ErrProtocolConversionUnsupported for
// rerank conversions (and the Responses conversions handled elsewhere). They
// live in different packages because relay/channel cannot import service, and
// service cannot import relay/channel. A later consolidation should move both
// users onto one sentinel in a package below both.
func IsEndpointProtocolUnsupported(err error) bool {
	return errors.Is(err, relaychannel.ErrEndpointProtocolUnsupported) ||
		errors.Is(err, service.ErrProtocolConversionUnsupported)
}

// EndpointProtocolUnsupportedAPIError maps a protocol-unsupported conversion
// error to the retry-eligible mapping error (503, no SkipRetry). The boolean is
// false for every other conversion error so callers keep their existing path.
// The mapping error code is shared with the Responses preflight skips so the
// channel health classifier records it as a protocol mismatch instead of a
// failing upstream, and so no channel is auto-banned for a local conversion.
func EndpointProtocolUnsupportedAPIError(err error) (*types.NewAPIError, bool) {
	if !IsEndpointProtocolUnsupported(err) {
		return nil, false
	}
	return types.NewErrorWithStatusCode(err, types.ErrorCodeChannelModelMappedError, http.StatusServiceUnavailable), true
}
