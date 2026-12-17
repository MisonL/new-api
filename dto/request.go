package dto

import (
	"net/http"

	"github.com/QuantumNous/new-api/relaykit/types"
)

// Request is the host-side copy of the request interface implemented by
// host-only request types (OpaqueOpenAIResponsesRequest). It mirrors
// relaykit/dto.Request so host-only types can satisfy relaykit's interface
// without relaykit depending on host packages.
type Request interface {
	GetTokenCountMeta() *types.TokenCountMeta
	IsStream(c *http.Request) bool
	SetModelName(modelName string)
}
