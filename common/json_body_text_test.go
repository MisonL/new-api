package common

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestJSONNULSanitizingReader(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "raw nul", body: "a\x00b", want: "a�b"},
		{name: "escaped nul", body: `a\u0000b`, want: `a\ufffdb`},
		{name: "literal escaped slash", body: `a\\u0000b`, want: `a\\u0000b`},
		{name: "active escape after literal slash", body: `a\\\u0000b`, want: `a\\\ufffdb`},
		{name: "other escape", body: `a\u000Ab`, want: `a\u000Ab`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := newJSONNULSanitizingReader(bytes.NewReader([]byte(tt.body)))
			got, err := io.ReadAll(reader)
			require.NoError(t, err)
			require.Equal(t, tt.want, string(got))
		})
	}
}

func TestJSONNULSanitizingReaderHandlesChunkBoundaries(t *testing.T) {
	reader := newJSONNULSanitizingReader(&oneByteReader{data: []byte("a\\\\\\u0000b\x00c")})
	got, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Equal(t, "a\\\\\\ufffdb�c", string(got))
}

func TestUnmarshalBodyReusableSanitizesJSONNUL(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader([]byte(`{"model":"m","messages":[{"role":"user","content":"a\u0000b"}]}`)))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request

	var payload struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, SanitizeJSONRequestBody(context))
	require.NoError(t, UnmarshalBodyReusable(context, &payload))
	require.Equal(t, "a�b", payload.Messages[0].Content)
	storage, err := GetBodyStorage(context)
	require.NoError(t, err)
	body, err := storage.Bytes()
	require.NoError(t, err)
	require.NotContains(t, string(body), `\u0000`)
	require.Contains(t, string(body), `\ufffd`)
}

func TestSanitizeJSONRequestBodyReplacesNULWithoutTouchingLiteral(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader([]byte("{\"content\":\"a\\\\u0000 b\\u0000 c\x00\"}")))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request

	require.NoError(t, SanitizeJSONRequestBody(context))
	storage, err := GetBodyStorage(context)
	require.NoError(t, err)
	body, err := storage.Bytes()
	require.NoError(t, err)
	require.Equal(t, "{\"content\":\"a\\\\u0000 b\\ufffd c�\"}", string(body))
	require.True(t, JSONRequestBodyWasSanitized(context))
}

type oneByteReader struct {
	data  []byte
	index int
}

func (r *oneByteReader) Read(target []byte) (int, error) {
	if r.index >= len(r.data) {
		return 0, io.EOF
	}
	target[0] = r.data[r.index]
	r.index++
	return 1, nil
}
