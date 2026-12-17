package service

import (
	"errors"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/require"
)

func TestNormalizeViolationFeeErrorPreservesUpstreamStatus(t *testing.T) {
	upstream := types.NewErrorWithStatusCode(
		errors.New("Failed check: SAFETY_CHECK_TYPE CSAM"),
		types.ErrorCodeBadResponseStatusCode, http.StatusForbidden)
	upstream.OriginalStatusCode = http.StatusBadGateway

	rewritten := NormalizeViolationFeeError(upstream)
	require.NotNil(t, rewritten)
	require.Equal(t, http.StatusForbidden, rewritten.StatusCode)
	require.Equal(t, http.StatusBadGateway, rewritten.OriginalStatusCode,
		"rebuilding the error must not lose the upstream status")
	require.Equal(t, types.ErrorCodeViolationFeeGrokCSAM, rewritten.GetErrorCode())
}

func TestNormalizeViolationFeeErrorPreservesUpstreamStatusForExistingCode(t *testing.T) {
	upstream := types.NewErrorWithStatusCode(
		errors.New("rejected"),
		types.ErrorCodeViolationFeeGrokCSAM, http.StatusBadRequest)
	upstream.OriginalStatusCode = http.StatusTooManyRequests

	rewritten := NormalizeViolationFeeError(upstream)
	require.NotNil(t, rewritten)
	require.Equal(t, http.StatusTooManyRequests, rewritten.OriginalStatusCode)
	require.True(t, types.IsSkipRetryError(rewritten))
}
