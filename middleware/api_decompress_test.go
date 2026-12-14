package middleware

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 受保护的 /api 路由只挂 RequestBodyIngressLimit，而它统计的是线上（压缩后）
// 字节；没有解压中间件时，带 Content-Encoding 的请求体把上限放大到压缩比量级。
// 这里的判别点是解压与上限绑定在一起：一个解压后超过上限的压缩体必须在
// 读取时失败，而不是被当作「压缩后很小的合法请求」。
func TestRequestBodyIngressLimitCountsDecompressedBytes(t *testing.T) {
	gin.SetMode(gin.TestMode)

	previous := constant.MaxRequestBodyMB
	constant.MaxRequestBodyMB = 1
	t.Cleanup(func() { constant.MaxRequestBodyMB = previous })

	payload := bytes.Repeat([]byte("a"), 4<<20) // 解压后 4MB，超过 1MB 上限
	compressed := compressZstdForTest(t, payload)
	require.Less(t, len(compressed), 1<<20, "sanity: the compressed fixture must fit under the ceiling")

	router := gin.New()
	router.Use(RequestBodyIngressLimit())
	router.POST("/api/user/passkey/register/begin", func(c *gin.Context) {
		_, err := io.ReadAll(c.Request.Body)
		if err != nil {
			require.True(t, common.IsRequestBodyTooLargeError(err), "unexpected read error: %v", err)
			c.Status(http.StatusRequestEntityTooLarge)
			return
		}
		c.Status(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/user/passkey/register/begin", bytes.NewReader(compressed))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Encoding", "zstd")
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, req)

	require.Equal(t, http.StatusRequestEntityTooLarge, recorder.Code,
		"a compressed body must be counted after decompression, not before")
}

// 普通未压缩请求体必须原样通过，且 Content-Encoding 不受影响。
func TestRequestBodyIngressLimitPassesPlainBody(t *testing.T) {
	gin.SetMode(gin.TestMode)

	router := gin.New()
	router.Use(RequestBodyIngressLimit())
	var got string
	router.POST("/api/x", func(c *gin.Context) {
		body, err := io.ReadAll(c.Request.Body)
		require.NoError(t, err)
		got = string(body)
		c.Status(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/x", bytes.NewBufferString(`{"a":1}`))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)

	require.Equal(t, http.StatusNoContent, recorder.Code)
	require.Equal(t, `{"a":1}`, got)
}

// 声明了 Content-Encoding 但内容不是合法压缩流时，读取必须报错而不是返回空体。
func TestRequestBodyIngressLimitSurfacesUndecodableBody(t *testing.T) {
	gin.SetMode(gin.TestMode)

	router := gin.New()
	router.Use(RequestBodyIngressLimit())
	router.POST("/api/x", func(c *gin.Context) {
		_, err := io.ReadAll(c.Request.Body)
		if err != nil {
			c.Status(http.StatusBadRequest)
			return
		}
		c.Status(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/x", bytes.NewBufferString("not-gzip"))
	req.Header.Set("Content-Encoding", "gzip")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)

	require.Equal(t, http.StatusBadRequest, recorder.Code)
}

// 解压后请求体长度不再等于线上的 Content-Length；必须置为 -1，否则下游按
// 压缩前长度判断空体、限长或转发时会读到与实际不符的值。
func TestRequestBodyIngressLimitResetsContentLengthAfterDecode(t *testing.T) {
	gin.SetMode(gin.TestMode)

	payload := []byte(`{"model":"gpt-5.5","input":"hello"}`)
	compressed := compressZstdForTest(t, payload)

	router := gin.New()
	router.Use(RequestBodyIngressLimit())
	var contentLength int64
	router.POST("/api/x", func(c *gin.Context) {
		contentLength = c.Request.ContentLength
		c.Status(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/x", bytes.NewReader(compressed))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "zstd")
	require.Positive(t, req.ContentLength)
	router.ServeHTTP(httptest.NewRecorder(), req)

	require.EqualValues(t, -1, contentLength, "ContentLength must not describe the compressed body")
}
