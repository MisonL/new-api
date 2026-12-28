// NUL 兼容必须发生在任何 JSON 扫描之前：Distribute 的选渠探测
// （getModelRequest -> ProbeTopLevelStringFields -> readJSONString）对 JSON 字符串里的
// 控制字符直接报错，若清洗挂在后面的 GetAndValidateRequest，raw NUL 请求在选渠阶段
// 就 400，修复根本不生效。
package middleware

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// nulRawNULBody 在 note 里放一个 raw NUL 0x00（JSON 协议非法，客户端误发）。
func nulRawNULBody() []byte {
	return []byte(`{"model":"gpt-5.5","max_tokens":16,"messages":[{"role":"user","content":"ok"}],"note":"tail` + "\x00" + `"}`)
}

// nulEscapeBody 在 note 里放一个合法的 \u0000 转义（解码后是 NUL 字符）。
func nulEscapeBody() []byte {
	return []byte(`{"model":"gpt-5.5","max_tokens":16,"messages":[{"role":"user","content":"ok"}],"note":"tail\u0000"}`)
}

func TestDistributeSanitizesNULRequestBodyBeforeChannelSelection(t *testing.T) {
	db := setupDistributorBootstrapTestDB(t)

	channel := &model.Channel{
		Id:     2411,
		Type:   constant.ChannelTypeOpenAI,
		Key:    "nul-chain-key",
		Status: common.ChannelStatusEnabled,
		Name:   "nul-chain-channel",
		Models: "gpt-5.5",
		Group:  "default",
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, channel.AddAbilities(nil))
	model.InitChannelCache()

	tests := []struct {
		name string
		path string
		body []byte
	}{
		{name: "chat raw NUL", path: "/v1/chat/completions", body: nulRawNULBody()},
		{name: "chat active escape", path: "/v1/chat/completions", body: nulEscapeBody()},
		{name: "claude messages raw NUL", path: "/v1/messages", body: nulRawNULBody()},
		{name: "claude messages active escape", path: "/v1/messages", body: nulEscapeBody()},
		{name: "responses raw NUL", path: "/v1/responses", body: nulRawNULBody()},
		{name: "responses active escape", path: "/v1/responses", body: nulEscapeBody()},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			var downstreamBody []byte
			var downstreamSanitized bool
			reached := false

			recorder := httptest.NewRecorder()
			router := gin.New()
			router.Use(func(c *gin.Context) {
				common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
				common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
				c.Next()
			})
			router.POST(testCase.path, Distribute(), func(c *gin.Context) {
				reached = true
				storage, err := common.GetBodyStorage(c)
				require.NoError(t, err)
				downstreamBody, err = io.ReadAll(storage)
				require.NoError(t, err)
				downstreamSanitized = common.JSONRequestBodyWasSanitized(c)
				c.Status(http.StatusOK)
			})

			request := httptest.NewRequest(http.MethodPost, testCase.path, bytes.NewReader(testCase.body))
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(recorder, request)

			require.True(t, reached, "带 NUL 的请求必须在选渠前完成清洗，不能停在 Distribute：%s", recorder.Body.String())
			require.Equal(t, http.StatusOK, recorder.Code)
			require.True(t, downstreamSanitized, "下游必须能看到清洗已发生的标记")
			require.NotContains(t, string(downstreamBody), "\x00")

			var decoded map[string]any
			require.NoError(t, common.Unmarshal(downstreamBody, &decoded))
			require.Equal(t, "tail\ufffd", decoded["note"])
		})
	}
}

// 超限 body 在 Distribute 就以 413 结束（与 controller 的口径一致），不再被
// 「invalid request」笼统归成 400。
func TestDistributeRejectsOversizedJSONBodyWith413(t *testing.T) {
	db := setupDistributorBootstrapTestDB(t)
	channel := &model.Channel{
		Id: 2412, Type: constant.ChannelTypeOpenAI, Key: "oversize-key",
		Status: common.ChannelStatusEnabled, Name: "oversize-channel",
		Models: "gpt-5.5", Group: "default",
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, channel.AddAbilities(nil))
	model.InitChannelCache()

	previousMax := constant.MaxRequestBodyMB
	constant.MaxRequestBodyMB = 1
	t.Cleanup(func() { constant.MaxRequestBodyMB = previousMax })

	reached := false
	recorder := httptest.NewRecorder()
	router := gin.New()
	router.Use(func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		c.Next()
	})
	router.POST("/v1/chat/completions", Distribute(), func(c *gin.Context) {
		reached = true
		c.Status(http.StatusOK)
	})

	body := `{"model":"gpt-5.5","input":"` + strings.Repeat("a", 2<<20) + `"}`
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, request)

	require.False(t, reached)
	require.Equal(t, http.StatusRequestEntityTooLarge, recorder.Code, recorder.Body.String())
}

type erroringClientBodyReader struct {
	err error
}

func (f *erroringClientBodyReader) Read([]byte) (int, error) { return 0, f.err }

// failingBodyStorage 模拟 body storage 读写失败（磁盘满、缓存文件丢失）。
type failingBodyStorage struct {
	err error
}

func (f *failingBodyStorage) Read([]byte) (int, error)       { return 0, f.err }
func (f *failingBodyStorage) Seek(int64, int) (int64, error) { return 0, f.err }
func (f *failingBodyStorage) Close() error                   { return nil }
func (f *failingBodyStorage) Bytes() ([]byte, error)         { return nil, f.err }
func (f *failingBodyStorage) Size() int64                    { return 8 }
func (f *failingBodyStorage) IsDisk() bool                   { return true }

// 清洗失败不得把带绝对路径的内部错误原文回显给客户端，并且存储类错误要按 507 归类。
func TestDistributeMapsBodyStorageFailureWithoutLeakingPaths(t *testing.T) {
	db := setupDistributorBootstrapTestDB(t)
	channel := &model.Channel{
		Id: 2413, Type: constant.ChannelTypeOpenAI, Key: "storage-fail-key",
		Status: common.ChannelStatusEnabled, Name: "storage-fail-channel",
		Models: "gpt-5.5", Group: "default",
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, channel.AddAbilities(nil))
	model.InitChannelCache()

	internalPath := "/var/lib/new-api/cache/body/body-9.tmp"
	tests := []struct {
		name       string
		err        error
		cached     bool
		wantStatus int
	}{
		{
			name:       "disk storage failure",
			err:        fmt.Errorf("%w: open %s: no space left on device", common.ErrRequiredDiskBodyStorageWrite, internalPath),
			cached:     true,
			wantStatus: http.StatusInsufficientStorage,
		},
		{
			// 上下文里已有缓存 storage 时，取它失败（含 Seek）是缓存本身的故障，按 507。
			name:       "cached storage seek failure",
			err:        fmt.Errorf("failed to seek body storage: open %s: no space left on device", internalPath),
			cached:     true,
			wantStatus: http.StatusInsufficientStorage,
		},
		{
			// 没有缓存时这次取 body 在读客户端正文，失败属客户端侧，仍是 400。
			name:       "client body read failure",
			err:        errors.New("unexpected EOF reading client body"),
			cached:     false,
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			reached := false
			recorder := httptest.NewRecorder()
			router := gin.New()
			router.Use(func(c *gin.Context) {
				common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
				c.Next()
			})
			router.POST("/v1/chat/completions", func(c *gin.Context) {
				if testCase.cached {
					c.Set(common.KeyBodyStorage, &failingBodyStorage{err: testCase.err})
				} else {
					c.Request.Body = io.NopCloser(&erroringClientBodyReader{err: testCase.err})
					c.Request.ContentLength = -1
				}
				c.Next()
			}, Distribute(), func(c *gin.Context) {
				reached = true
				c.Status(http.StatusOK)
			})

			request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-5.5"}`))
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(recorder, request)

			require.False(t, reached)
			require.Equal(t, testCase.wantStatus, recorder.Code, recorder.Body.String())
			require.NotContains(t, recorder.Body.String(), internalPath, "内部路径不得回显给客户端")
		})
	}
}
