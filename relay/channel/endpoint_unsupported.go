package channel

import (
	"errors"
	"fmt"
)

// ErrEndpointProtocolUnsupported marks a conversion failure caused by the
// channel protocol itself not implementing the requested endpoint. It is
// distinct from a malformed request (which fails the same way on every
// channel) and from a transient upstream failure: another channel of a
// compatible protocol can serve the request, so the relay layer may fail over.
var ErrEndpointProtocolUnsupported = errors.New("endpoint protocol unsupported")

// EndpointUnsupportedError builds the protocol-level conversion error for an
// endpoint that a channel protocol does not implement at all.
func EndpointUnsupportedError(protocol, endpoint string) error {
	return fmt.Errorf("%w: %s does not support the %s endpoint", ErrEndpointProtocolUnsupported, protocol, endpoint)
}
