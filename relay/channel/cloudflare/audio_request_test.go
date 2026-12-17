package cloudflare

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// ConvertAudioRequest 解析出的 multipart 临时文件必须在本次请求内清理。
//
// 入口的 UnmarshalBodyReusable 只把文本字段解码进 AudioRequest，从不留下
// MultipartForm。旧实现调用 c.Request.FormFile，由它把请求体解析成表单：
// 超过内存阈值的文件落到 TMPDIR，而 adaptor 从不调用 RemoveAll，每个大文件
// 转写/翻译请求都会在临时目录留下一份完整的音频文件，直到操作系统清理。
// 请求体上限 128MB，FormFile 自己的阈值只有 32MB，中间这一段都会泄漏。
func TestConvertAudioRequestRemovesMultipartTempFiles(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tempDir := t.TempDir()
	t.Setenv("TMPDIR", tempDir)

	// 请求体上限保持默认；把 multipart 内存阈值压到 1MB，让 33MB 文件落盘。
	// 33MB 同时高于 FormFile 的 32MB 默认阈值，旧实现同样会落盘。
	previousLimit := constant.MaxFileDownloadMB
	constant.MaxFileDownloadMB = 1
	t.Cleanup(func() { constant.MaxFileDownloadMB = previousLimit })

	fileBytes := bytes.Repeat([]byte("RIFF"), 33*1024*1024/4)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField("model", "@cf/openai/whisper"))
	part, err := writer.CreateFormFile("file", "sample.wav")
	require.NoError(t, err)
	_, err = part.Write(fileBytes)
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/audio/transcriptions", bytes.NewReader(body.Bytes()))
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())

	var audioRequest dto.AudioRequest
	require.NoError(t, common.UnmarshalBodyReusable(c, &audioRequest))
	require.Equal(t, "@cf/openai/whisper", audioRequest.Model)
	require.Nil(t, c.Request.MultipartForm, "precondition: the entry must not leave a parsed multipart form behind")

	adaptor := &Adaptor{}
	reader, err := adaptor.ConvertAudioRequest(c, &relaycommon.RelayInfo{}, audioRequest)
	require.NoError(t, err)
	require.NotNil(t, reader)

	got, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Equal(t, len(fileBytes), len(got))

	leftovers, err := filepath.Glob(filepath.Join(tempDir, "multipart-*"))
	require.NoError(t, err)
	require.Empty(t, leftovers, "multipart temp files must be removed before the request ends")
}
