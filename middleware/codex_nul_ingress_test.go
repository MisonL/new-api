package middleware

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Codex turn / compact 的 opaque ingress 在 Distribute 之前扫描 body，而扫描的
// 字符串跳读把 raw 控制字符直接当错误：含 raw NUL 的请求必须在这一步先清洗，
// 否则它在选渠前就 400，Distribute 的清洗永远不会执行。
func TestCodexResponsesOpaqueReplayIngressSanitizesRawNULBeforeMetadataScan(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousConfig := common.GetDiskCacheConfig()
	common.SetDiskCacheConfig(common.DiskCacheConfig{
		Enabled:     true,
		ThresholdMB: 1,
		MaxSizeMB:   64,
		Path:        t.TempDir(),
	})
	common.ResetDiskCacheUsage()
	t.Cleanup(func() {
		common.SetDiskCacheConfig(previousConfig)
		common.SyncDiskCacheStats()
	})

	tests := []struct {
		name     string
		path     string
		metadata string
	}{
		{name: "direct compact", path: "/v1/responses/compact"},
		{name: "ordinary Codex turn", path: "/v1/responses", metadata: `{"request_kind":"turn"}`},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			reached := false
			var downstream []byte
			var sanitized bool
			router := gin.New()
			router.Use(DecompressRequestMiddleware())
			router.Use(func(c *gin.Context) {
				c.Set("token_id", 1)
				c.Next()
			})
			router.Use(BodyStorageCleanup())
			router.Use(CodexResponsesOpaqueReplayIngress())
			router.POST("/*path", func(c *gin.Context) {
				reached = true
				storage, err := common.GetBodyStorage(c)
				require.NoError(t, err)
				downstream, err = io.ReadAll(storage)
				require.NoError(t, err)
				sanitized = common.JSONRequestBodyWasSanitized(c)
				c.Status(http.StatusNoContent)
			})

			payload := []byte(`{"model":"gpt-5.5","input":[{"type":"message","role":"user","content":"tail` + "\x00" + ` head"}]}`)
			request := httptest.NewRequest(http.MethodPost, testCase.path, bytes.NewReader(payload))
			request.Header.Set("Content-Type", gin.MIMEJSON)
			if testCase.metadata != "" {
				request.Header.Set("X-Codex-Turn-Metadata", testCase.metadata)
			}
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)

			require.True(t, reached, "raw NUL 请求必须在 metadata 扫描前被清洗，实际停在 ingress：%s", recorder.Body.String())
			require.Equal(t, http.StatusNoContent, recorder.Code)
			require.True(t, sanitized)
			require.NotContains(t, string(downstream), "\x00")
			var decoded map[string]any
			require.NoError(t, common.Unmarshal(downstream, &decoded))
			require.Contains(t, decoded["input"], map[string]any{
				"type": "message", "role": "user", "content": "tail\ufffd head",
			})
			// 请求结束后 BodyStorageCleanup 必须释放清洗后的落盘 storage：只剩缓存目录
			// 骨架、没有残留文件，否则每个请求都会漏一份大 body 的临时文件。
			entries, err := os.ReadDir(common.GetDiskCacheDir())
			require.NoError(t, err)
			require.Empty(t, entries, "请求结束后不得残留 body 缓存文件：%v", entries)
		})
	}
}

// 只含合法 \u0000 转义的落盘 body 也必须清洗：解码后是 U+0000，上游会按
// 「Prompt text cannot contain a NUL」拒绝，与内存 body 行为一致。清洗保持落盘介质，
// 且活动转义替换等长，body 长度不变。
func TestCodexResponsesOpaqueReplayIngressRewritesDiskBodyWithLegalEscape(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousConfig := common.GetDiskCacheConfig()
	common.SetDiskCacheConfig(common.DiskCacheConfig{
		Enabled:     true,
		ThresholdMB: 1,
		MaxSizeMB:   64,
		Path:        t.TempDir(),
	})
	common.ResetDiskCacheUsage()
	t.Cleanup(func() {
		common.SetDiskCacheConfig(previousConfig)
		common.SyncDiskCacheStats()
	})

	payload := []byte(`{"model":"gpt-5.5","input":"tail\u0000 head"}`)
	reached := false
	var downstream []byte
	var sanitized bool
	var stayedDisk bool
	router := gin.New()
	router.Use(DecompressRequestMiddleware())
	router.Use(func(c *gin.Context) {
		c.Set("token_id", 1)
		c.Next()
	})
	router.Use(BodyStorageCleanup())
	router.Use(CodexResponsesOpaqueReplayIngress())
	router.POST("/*path", func(c *gin.Context) {
		reached = true
		storage, err := common.GetBodyStorage(c)
		require.NoError(t, err)
		stayedDisk = storage.IsDisk()
		downstream, err = io.ReadAll(storage)
		require.NoError(t, err)
		sanitized = common.JSONRequestBodyWasSanitized(c)
		c.Status(http.StatusNoContent)
	})

	request := httptest.NewRequest(http.MethodPost, "/v1/responses/compact", bytes.NewReader(payload))
	request.Header.Set("Content-Type", gin.MIMEJSON)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	require.True(t, reached, recorder.Body.String())
	require.Equal(t, http.StatusNoContent, recorder.Code)
	require.True(t, stayedDisk, "落盘 body 清洗后不该被重建为内存 storage")
	require.True(t, sanitized, "落盘 body 的活动转义同样必须清洗")
	require.Equal(t, len(payload), len(downstream), "活动转义替换是等长改写")
	require.NotContains(t, string(downstream), `\u0000`, "下游不得再拿到活动 NUL 转义")
	require.Contains(t, string(downstream), `\ufffd`)
	require.NotContains(t, string(downstream), "\x00")
	var decoded map[string]any
	require.NoError(t, common.Unmarshal(downstream, &decoded))
	require.Equal(t, "tail� head", decoded["input"], "解码结果必须是 U+FFFD，不能是 U+0000")
	entries, err := os.ReadDir(common.GetDiskCacheDir())
	require.NoError(t, err)
	require.Empty(t, entries, "请求结束后不得残留 body 缓存文件：%v", entries)
}

// ingress 中止时不能把落盘 body 留在磁盘上：这里请求上下文在 spool 之前就已取消，
// CreateRequiredDiskBodyStorageFromReaderWithContext 的首轮读循环立即返回
// context.Canceled，ingress 按 400 abort，body 的释放依赖 router.Use(BodyStorageCleanup())。
// 这条用例钉住「abort 路径同样回收缓存文件」，并确认客户端取消不按 507 归类；清洗
// 重写阶段被取消的归类另由 TestSanitizeJSONRequestBodyKeepsContextCancellationOutOfStorageSentinel 钉。
func TestCodexResponsesOpaqueReplayIngressAbandonCleansDiskBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cacheDir := t.TempDir()
	previousConfig := common.GetDiskCacheConfig()
	common.SetDiskCacheConfig(common.DiskCacheConfig{
		Enabled:     true,
		ThresholdMB: 1,
		MaxSizeMB:   64,
		Path:        cacheDir,
	})
	common.ResetDiskCacheUsage()
	t.Cleanup(func() {
		common.SetDiskCacheConfig(previousConfig)
		common.SyncDiskCacheStats()
	})

	router := gin.New()
	router.Use(DecompressRequestMiddleware())
	router.Use(func(c *gin.Context) {
		c.Set("token_id", 1)
		c.Next()
	})
	// 与生产一致：BodyStorageCleanup 是引擎级 router.Use，注册在 ingress 之前，
	// 这样即使 ingress abort（不再调 c.Next()），它的后置清理照样执行。
	router.Use(BodyStorageCleanup())
	router.Use(CodexResponsesOpaqueReplayIngress())
	reached := false
	router.POST("/*path", func(c *gin.Context) {
		reached = true
		c.Status(http.StatusNoContent)
	})

	payload := []byte(`{"model":"gpt-5.5","input":"tail` + "\x00" + ` head"}`)
	request := httptest.NewRequest(http.MethodPost, "/v1/responses/compact", bytes.NewReader(payload))
	request.Header.Set("Content-Type", gin.MIMEJSON)
	canceled, cancel := context.WithCancel(request.Context())
	cancel()
	request = request.WithContext(canceled)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	require.False(t, reached, "spool 阶段被取消后请求必须中止")
	require.NotEqual(t, http.StatusInsufficientStorage, recorder.Code, "客户端取消不得按 507 归类")
	entries, err := os.ReadDir(common.GetDiskCacheDir())
	require.NoError(t, err)
	require.Empty(t, entries, "ingress 中止后不得残留 body 缓存文件：%v", entries)
}

// 超过 32 MiB 的本地 Codex compaction body 会先经过 CodexLocalCompactionIngressReduction
// 的严格 JSON 解析（它注册在 CodexResponsesOpaqueReplayIngress 之前），raw NUL 必须在
// 解析前清洗，否则 400 发生在任何清洗点之前。
func TestCodexLocalCompactionReductionSanitizesOversizedRawNULBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousWriter := gin.DefaultErrorWriter
	var logs bytes.Buffer
	gin.DefaultErrorWriter = &logs
	t.Cleanup(func() { gin.DefaultErrorWriter = previousWriter })

	item := strings.Repeat("a", 1<<20)
	var builder strings.Builder
	builder.WriteString(`{"model":"gpt-5.5","input":[`)
	for index := 0; index < 33; index++ {
		if index > 0 {
			builder.WriteByte(',')
		}
		content := item
		if index == 1 {
			content = "tail" + "\x00" + "head" + item
		}
		builder.WriteString(`{"type":"message","role":"user","content":"` + content + `"}`)
	}
	builder.WriteString(`]}`)
	payload := []byte(builder.String())
	require.Greater(t, len(payload), service.CodexLocalCompactionIngressReductionThresholdBytes)

	reached := false
	var downstream []byte
	var sanitized bool
	router := gin.New()
	router.Use(DecompressRequestMiddleware())
	router.Use(func(c *gin.Context) {
		c.Set("token_id", 1)
		c.Next()
	})
	router.Use(BodyStorageCleanup())
	router.Use(CodexLocalCompactionIngressReduction())
	router.Use(CodexResponsesOpaqueReplayIngress())
	router.POST("/*path", func(c *gin.Context) {
		reached = true
		storage, err := common.GetBodyStorage(c)
		require.NoError(t, err)
		downstream, err = io.ReadAll(storage)
		require.NoError(t, err)
		sanitized = common.JSONRequestBodyWasSanitized(c)
		c.Status(http.StatusNoContent)
	})

	request := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(payload))
	request.Header.Set("Content-Type", gin.MIMEJSON)
	request.Header.Set("X-Codex-Turn-Metadata", `{"request_kind":"compaction","compaction":{"implementation":"responses"}}`)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	require.True(t, reached, "超限本地 compaction body 含 raw NUL 时停在缩减层：%d %s", recorder.Code, recorder.Body.String())
	require.Equal(t, http.StatusNoContent, recorder.Code)
	require.NotContains(t, string(downstream), "\x00")
	// 缩减层的流式清洗必须留下运维可见的痕迹：置已清洗标记并记一条 warn。
	// 少了这段，>32 MiB 路径被改写也不会告警，运维侧看不到 NUL 清洗发生过。
	require.True(t, sanitized, "缩减层清洗后必须置 request_body_nul_sanitized 标记")
	warnText := "request JSON contained NUL text"
	require.Contains(t, logs.String(), warnText, "缩减层清洗必须记一条 warn")
	require.Equal(t, 1, strings.Count(logs.String(), warnText),
		"缩减层与后续 ingress 合起来只能记一条 warn，实际：%s", logs.String())
}

// jimeng / kling 适配器在 TokenAuth 与 Distribute 之前读 body，raw NUL 会让它们
// 直接 400（jimeng）或静默不转换（kling），清洗同样要前移到适配器入口。
func TestJimengRequestConvertSanitizesRawNULBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	reached := false
	var downstream []byte
	router := gin.New()
	router.Use(JimengRequestConvert())
	router.POST("/*path", func(c *gin.Context) {
		reached = true
		body, err := io.ReadAll(c.Request.Body)
		require.NoError(t, err)
		downstream = body
		c.Status(http.StatusNoContent)
	})

	payload := []byte(`{"req_key":"high_aes_general_v20_L","prompt":"tail` + "\x00" + ` head"}`)
	request := httptest.NewRequest(http.MethodPost, "/jimeng/submit?Action=CVSync2AsyncSubmitTask", bytes.NewReader(payload))
	request.Header.Set("Content-Type", gin.MIMEJSON)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	require.True(t, reached, "raw NUL 请求应在适配器里先清洗，实际被拒：%s", recorder.Body.String())
	require.Equal(t, http.StatusNoContent, recorder.Code)
	require.NotContains(t, string(downstream), "\x00")
	require.Contains(t, string(downstream), "\ufffd")
}

// KlingRequestConvert 与 jimeng 适配器同样在 TokenAuth、Distribute 之前读 body：
// raw NUL 请求必须在这里先清洗，否则 UnmarshalBodyReusable 失败后适配器会静默跳过转换。
func TestKlingRequestConvertSanitizesRawNULBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	reached := false
	var downstream []byte
	router := gin.New()
	router.Use(KlingRequestConvert())
	router.POST("/*path", func(c *gin.Context) {
		reached = true
		body, err := io.ReadAll(c.Request.Body)
		require.NoError(t, err)
		downstream = body
		c.Status(http.StatusNoContent)
	})

	payload := []byte(`{"model_name":"kling-v2","prompt":"tail` + "\x00" + ` head"}`)
	request := httptest.NewRequest(http.MethodPost, "/kling/v1/videos/text2video", bytes.NewReader(payload))
	request.Header.Set("Content-Type", gin.MIMEJSON)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	require.True(t, reached)
	require.Equal(t, http.StatusNoContent, recorder.Code)
	require.NotContains(t, string(downstream), "\x00")
	require.Contains(t, string(downstream), "\ufffd")
	require.Contains(t, string(downstream), "kling-v2")
}

// 同一请求多次调用清洗入口（Distribute -> GetAndValidateRequest -> GetAndValidateClaudeRequest）
// 只记一条 warn，且文案里是字面的 \u0000 而不是被 Go 转义出的 NUL 字符。
func TestSanitizeAndLogJSONBodyWarnsOncePerRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousWriter := gin.DefaultErrorWriter
	var logs bytes.Buffer
	gin.DefaultErrorWriter = &logs
	t.Cleanup(func() { gin.DefaultErrorWriter = previousWriter })

	body := `{"model":"m","messages":[{"role":"user","content":"tail\u0000"}]}`
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	context, _ := gin.CreateTestContext(recorder)
	context.Request = request
	storage, err := common.CreateBodyStorage([]byte(body))
	require.NoError(t, err)
	t.Cleanup(func() { _ = storage.Close() })
	context.Set(common.KeyBodyStorage, storage)

	for range 3 {
		require.NoError(t, helper.SanitizeAndLogJSONBody(context))
	}

	output := logs.String()
	require.Equal(t, 1, strings.Count(output, "request JSON contained NUL text"), "每请求只应记一条 warn：%s", output)
	require.Contains(t, output, `\u0000 escape`, "warn 文案里应是字面的反斜杠 u0000")
	require.NotContains(t, output, string(byte(0)), "warn 文案里不得出现真 NUL 字符")
}
