package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type errorHandlerTrackingBody struct {
	readErr   error
	closeSeen bool
}

func (b *errorHandlerTrackingBody) Read([]byte) (int, error) {
	if b.readErr != nil {
		return 0, b.readErr
	}
	return 0, io.EOF
}

func (b *errorHandlerTrackingBody) Close() error {
	b.closeSeen = true
	return nil
}

func TestRelayErrorHandlerClassifiesHTML413(t *testing.T) {
	t.Parallel()

	resp := &http.Response{
		StatusCode: http.StatusRequestEntityTooLarge,
		Body:       io.NopCloser(strings.NewReader("<html><body>413 Request Entity Too Large</body></html>")),
	}

	err := RelayErrorHandler(context.Background(), resp, false)

	require.NotNil(t, err)
	require.Equal(t, http.StatusRequestEntityTooLarge, err.StatusCode)
	require.Equal(t, types.ErrorCodeUpstreamRequestTooLarge, err.GetErrorCode())
	require.Contains(t, err.Error(), "upstream request too large")
}

func TestRelayErrorHandlerRejectsNilResponseWithoutPanicking(t *testing.T) {
	t.Parallel()

	err := RelayErrorHandler(context.Background(), nil, false)

	require.NotNil(t, err)
	require.Equal(t, http.StatusBadGateway, err.StatusCode)
	require.Equal(t, types.ErrorCodeEmptyResponse, err.GetErrorCode())
	require.Contains(t, err.Error(), "upstream response is nil")
}

func TestRelayErrorHandlerRejectsNilResponseBodyWithoutPanicking(t *testing.T) {
	t.Parallel()

	err := RelayErrorHandler(context.Background(), &http.Response{StatusCode: http.StatusBadGateway}, false)

	require.NotNil(t, err)
	require.Equal(t, http.StatusBadGateway, err.StatusCode)
	require.Equal(t, types.ErrorCodeEmptyResponse, err.GetErrorCode())
	require.Contains(t, err.Error(), "upstream response body is nil")
}

func TestRelayErrorHandlerClosesBodyWhenReadFails(t *testing.T) {
	body := &errorHandlerTrackingBody{readErr: errors.New("read failed")}
	resp := &http.Response{StatusCode: http.StatusBadGateway, Body: body}

	err := RelayErrorHandler(context.Background(), resp, false)

	require.NotNil(t, err)
	require.True(t, body.closeSeen)
}

func TestRelayErrorHandlerClassifiesJSON413WithoutDroppingUpstreamMessage(t *testing.T) {
	t.Parallel()

	resp := &http.Response{
		StatusCode: http.StatusRequestEntityTooLarge,
		Body: io.NopCloser(strings.NewReader(`{
			"error": {
				"message": "context window exceeded",
				"type": "invalid_request_error",
				"code": "context_length_exceeded"
			}
		}`)),
	}

	err := RelayErrorHandler(context.Background(), resp, false)

	require.NotNil(t, err)
	require.Equal(t, http.StatusRequestEntityTooLarge, err.StatusCode)
	require.Equal(t, types.ErrorCodeUpstreamRequestTooLarge, err.GetErrorCode())
	require.Contains(t, err.Error(), "context window exceeded")
	require.Equal(t, "context_length_exceeded", err.ToOpenAIError().Code)
}

func TestRelayErrorHandlerNormalizesGatewayWrappedRequestParameterErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		body string
	}{
		{
			name: "structured missing encrypted content",
			body: `{"error":{"message":"Missing required parameter: 'input[278].encrypted_content'.","type":"invalid_request_error","param":"input[278].encrypted_content","code":"missing_required_parameter"}}`,
		},
		{
			name: "message only missing encrypted content",
			body: `{"error":{"message":"[ObjectParam] [input[278].encrypted_content] [missing_required_parameter] Missing required parameter: 'input[278].encrypted_content'."}}`,
		},
		{
			name: "nested missing encrypted content",
			body: `{"error":{"message":"Missing required parameter: 'input[10].content[1].encrypted_content'.","type":"invalid_request_error","param":"input[10].content[1].encrypted_content","code":"missing_required_parameter"}}`,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			resp := &http.Response{
				StatusCode: http.StatusBadGateway,
				Body:       io.NopCloser(strings.NewReader(tt.body)),
			}

			err := RelayErrorHandler(context.Background(), resp, false)

			require.NotNil(t, err)
			require.Equal(t, http.StatusBadRequest, err.StatusCode)
			// The rewrite keeps the upstream status discoverable so
			// evidence classifiers can tell a 5xx lookalike apart from a
			// genuine client 400.
			require.Equal(t, http.StatusBadGateway, err.OriginalStatusCode)
			require.True(t, types.IsSkipRetryError(err))
			require.Contains(t, strings.ToLower(err.Error()), "encrypted_content")
		})
	}
}

func TestRelayErrorHandlerKeepsActualGatewayErrorsRetryable(t *testing.T) {
	t.Parallel()

	resp := &http.Response{
		StatusCode: http.StatusBadGateway,
		Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"upstream temporarily unavailable","type":"server_error","code":"server_error"}}`)),
	}

	err := RelayErrorHandler(context.Background(), resp, false)

	require.NotNil(t, err)
	require.Equal(t, http.StatusBadGateway, err.StatusCode)
	require.False(t, types.IsSkipRetryError(err))
}

func TestRelayErrorHandlerParsesRetryAfterSeconds(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Retry-After": []string{"42"}},
		Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"rate limited","code":"rate_limit_exceeded"}}`)),
	}

	err := RelayErrorHandler(context.Background(), resp, false)

	require.NotNil(t, err)
	require.Equal(t, 42, err.RetryAfterSeconds)
}

func TestResetStatusCode(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name             string
		statusCode       int
		statusCodeConfig string
		expectedCode     int
		expectedOriginal int
	}{
		{
			name:             "map string value",
			statusCode:       429,
			statusCodeConfig: `{"429":"503"}`,
			expectedCode:     503,
			expectedOriginal: 429,
		},
		{
			name:             "map int value",
			statusCode:       429,
			statusCodeConfig: `{"429":503}`,
			expectedCode:     503,
			expectedOriginal: 429,
		},
		{
			name:             "skip invalid string value",
			statusCode:       429,
			statusCodeConfig: `{"429":"bad-code"}`,
			expectedCode:     429,
			expectedOriginal: 0,
		},
		{
			name:             "skip status code 200",
			statusCode:       200,
			statusCodeConfig: `{"200":503}`,
			expectedCode:     200,
			expectedOriginal: 0,
		},
	}

	for _, tc := range testCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			newAPIError := &types.NewAPIError{
				StatusCode: tc.statusCode,
			}
			ResetStatusCode(newAPIError, tc.statusCodeConfig)
			require.Equal(t, tc.expectedCode, newAPIError.StatusCode)
			require.Equal(t, tc.expectedOriginal, newAPIError.OriginalStatusCode)
		})
	}
}

func TestRelayErrorHandlerTruncatesInvalidJSONBodyInLog(t *testing.T) {
	withDebugEnabled(t, false)

	body := strings.Repeat("b", common.LocalLogContentLimit+256)
	var logBuffer bytes.Buffer

	common.LogWriterMu.Lock()
	oldWriter := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = &logBuffer
	common.LogWriterMu.Unlock()
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultErrorWriter = oldWriter
		common.LogWriterMu.Unlock()
	})

	resp := &http.Response{
		StatusCode: http.StatusInternalServerError,
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	newAPIError := RelayErrorHandler(context.Background(), resp, false)

	require.NotNil(t, newAPIError)
	require.Equal(t, "bad response status code 500", newAPIError.Error())
	require.Contains(t, logBuffer.String(), "[truncated")
	require.Contains(t, logBuffer.String(), fmt.Sprintf("original_length=%d", len(body)))
	require.NotContains(t, logBuffer.String(), strings.Repeat("b", common.LocalLogContentLimit+1))
}

func TestRelayErrorHandlerKeepsStructuredErrorMessage(t *testing.T) {
	message := strings.Repeat("c", common.LocalLogContentLimit+256)
	body := `{"message":"` + message + `"}`
	resp := &http.Response{
		StatusCode: http.StatusInternalServerError,
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	newAPIError := RelayErrorHandler(context.Background(), resp, false)

	require.NotNil(t, newAPIError)
	require.Equal(t, message, newAPIError.Error())
}

func TestRelayErrorHandlerKeepsOpenAIErrorMessage(t *testing.T) {
	message := strings.Repeat("d", common.LocalLogContentLimit+256)
	body := `{"error":{"message":"` + message + `","type":"server_error","code":"server_error"}}`
	resp := &http.Response{
		StatusCode: http.StatusInternalServerError,
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	newAPIError := RelayErrorHandler(context.Background(), resp, false)

	require.NotNil(t, newAPIError)
	require.Equal(t, message, newAPIError.Error())
}

func TestRelayErrorHandlerKeepsInvalidJSONBodyInDebugLog(t *testing.T) {
	withDebugEnabled(t, true)

	body := strings.Repeat("e", common.LocalLogContentLimit+256)
	var logBuffer bytes.Buffer

	common.LogWriterMu.Lock()
	oldWriter := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = &logBuffer
	common.LogWriterMu.Unlock()
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultErrorWriter = oldWriter
		common.LogWriterMu.Unlock()
	})

	resp := &http.Response{
		StatusCode: http.StatusInternalServerError,
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	newAPIError := RelayErrorHandler(context.Background(), resp, false)

	require.NotNil(t, newAPIError)
	require.NotContains(t, logBuffer.String(), "[truncated")
	require.Contains(t, logBuffer.String(), body)
}

func TestRelayErrorHandlerRedactsSensitiveBodyWhenBodyIsShown(t *testing.T) {
	resp := &http.Response{
		StatusCode: http.StatusBadGateway,
		Body: io.NopCloser(strings.NewReader(
			"upstream failed; Authorization: Bearer bearer-secret-123; " +
				"Api-Key: api-secret-456; https://provider.example/v1/responses?signature=signed-secret",
		)),
	}

	newAPIError := RelayErrorHandler(context.Background(), resp, true)

	require.NotNil(t, newAPIError)
	message := newAPIError.Error()
	for _, secret := range []string{"bearer-secret-123", "api-secret-456", "signed-secret", "provider.example"} {
		require.NotContains(t, message, secret)
	}
	require.Contains(t, message, "Authorization: Bearer ***")
	require.Contains(t, message, "Api-Key: ***")
}

func withDebugEnabled(t *testing.T, enabled bool) {
	t.Helper()

	oldDebug := common.DebugEnabled
	common.DebugEnabled = enabled
	t.Cleanup(func() {
		common.DebugEnabled = oldDebug
	})
}
