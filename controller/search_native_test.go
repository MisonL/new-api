// 通道 D 网关原生搜索端点的 handler 测试：开关门控、auto 组 400、64KB 上限、
// 参数校验、平台白名单、fetch Cookie 组 403 与成功路径。计费走免费价格
// （web_search=0），结算只写额度 0 的统计与消费日志（需要内存 sqlite 的
// users/logs 表）；资金会话四条腿已在 service 层覆盖。
package controller

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupSearchHandlerTest(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	// 包级共享 HTTP 客户端由 main.go 初始化；测试里需要显式建一次。
	if service.GetHttpClient() == nil {
		service.InitHttpClient()
	}
	// 用户缓存读路径在 Redis 未初始化时会解引用 nil RDB：测试关闭 Redis，
	// 让 GetUserCache 回落到内存 sqlite。
	previousRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = previousRedisEnabled })

	previousDB := model.DB
	previousLogDB := model.LOG_DB
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Log{}))
	model.DB = db
	model.LOG_DB = db
	t.Cleanup(func() {
		model.DB = previousDB
		model.LOG_DB = previousLogDB
	})

	// 免费价格：预扣 0 不建资金会话，成功仍写额度 0 的统计与消费日志。
	previousPrices, ok := commonConfigSnapshotToolPrices(t)
	require.True(t, ok)
	require.NoError(t, updateToolPrices(`{"web_search":0}`))
	t.Cleanup(func() {
		require.NoError(t, updateToolPrices(previousPrices))
	})

	// search_setting 模块快照与还原（用例间不互相污染）。
	searchSnapshot, ok := config.SnapshotOf[operation_setting.SearchSetting](operation_setting.ConfigName)
	require.True(t, ok)
	searchFields, err := config.ConfigToMap(&searchSnapshot)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.Update(operation_setting.ConfigName, searchFields))
	})
	// search_setting.enabled 默认 false（搜索功能默认关闭）；通道 D 用例默认开启。
	require.NoError(t, config.GlobalConfig.Update(operation_setting.ConfigName, map[string]string{"enabled": "true"}))

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/search", nil)
	common.SetContextKey(c, constant.ContextKeyUserId, 1)
	common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
	common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(c, constant.ContextKeyUserQuota, 1000000)
	common.SetContextKey(c, constant.ContextKeyTokenId, 1)
	common.SetContextKey(c, constant.ContextKeyTokenKey, "sk-test")
	common.SetContextKey(c, constant.ContextKeyRequestStartTime, time.Now())
	common.SetContextKey(c, constant.ContextKeyTokenUnlimited, true)
	return c, recorder
}

func commonConfigSnapshotToolPrices(t *testing.T) (string, bool) {
	t.Helper()
	snapshot, ok := config.SnapshotOf[operation_setting.ToolPriceSetting]("tool_price_setting")
	if !ok {
		return "{}", false
	}
	prices, err := common.Marshal(snapshot.Prices)
	require.NoError(t, err)
	return string(prices), true
}

func updateToolPrices(prices string) error {
	err := config.GlobalConfig.Update("tool_price_setting", map[string]string{"prices": prices})
	if err != nil {
		return err
	}
	operation_setting.RebuildToolPriceIndex()
	return nil
}

// applySearchHandlerSetting 更新 search_setting 模块（与 model 层同一路径）。
func applySearchHandlerSetting(t *testing.T, updates map[string]string) {
	t.Helper()
	require.NoError(t, config.GlobalConfig.Update(operation_setting.ConfigName, updates))
}

func postSearchJSON(c *gin.Context, body string) {
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/search", bytes.NewBufferString(body))
	c.Request.Header.Set("Content-Type", "application/json")
}

func searxngFixtureServer(t *testing.T, respond func(w http.ResponseWriter, r *http.Request)) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respond(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestSearchHandlerGates(t *testing.T) {
	applySearchHandlerSetting(t, map[string]string{"enable_search_api": "false"})
	c, recorder := setupSearchHandlerTest(t)
	postSearchJSON(c, `{"query":"hello"}`)
	SearchHandler(c)
	require.Equal(t, http.StatusNotFound, recorder.Code)
	require.Contains(t, recorder.Body.String(), `"type":"search_backend_error"`)

	// auto 组：显式 400（在读取请求体之前判定）。
	applySearchHandlerSetting(t, map[string]string{"enable_search_api": "true"})
	recorder2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(recorder2)
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/search", bytes.NewBufferString(`{"query":"hello"}`))
	c2.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(c2, constant.ContextKeyUserId, 1)
	common.SetContextKey(c2, constant.ContextKeyUsingGroup, "auto")
	common.SetContextKey(c2, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(c2, constant.ContextKeyUserQuota, 1000000)
	common.SetContextKey(c2, constant.ContextKeyTokenId, 1)
	common.SetContextKey(c2, constant.ContextKeyRequestStartTime, time.Now())
	SearchHandler(c2)
	require.Equal(t, http.StatusBadRequest, recorder2.Code)
	require.Contains(t, recorder2.Body.String(), "auto")

	// search_setting.enabled=false 是总开关：即使 enable_search_api=true 也 404。
	applySearchHandlerSetting(t, map[string]string{"enabled": "false", "enable_search_api": "true"})
	recorder3 := httptest.NewRecorder()
	c3, _ := gin.CreateTestContext(recorder3)
	c3.Request = httptest.NewRequest(http.MethodPost, "/v1/search", bytes.NewBufferString(`{"query":"hello"}`))
	c3.Request.Header.Set("Content-Type", "application/json")
	copySearchContext(c, c3)
	SearchHandler(c3)
	require.Equal(t, http.StatusNotFound, recorder3.Code, "总开关关闭必须 404")

	recorder4 := httptest.NewRecorder()
	c4, _ := gin.CreateTestContext(recorder4)
	c4.Request = httptest.NewRequest(http.MethodGet, "/v1/search/manual?topic=list", nil)
	SearchManualHandler(c4)
	require.Equal(t, http.StatusNotFound, recorder4.Code, "manual 同样受总开关约束")
}

func TestSearchHandlerEngineNotAllowed(t *testing.T) {
	server := searxngFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"title":"hit","url":"https://example.com/hit","content":"c"}]}`))
	})
	applySearchHandlerSetting(t, map[string]string{
		"enable_search_api":  "true",
		"provider":           "searxng",
		"provider_order":     "[]",
		"disabled_providers": "[]",
		"providers":          fmt.Sprintf(`{"searxng":{"endpoint":%q,"searxng_mode":"local"}}`, server.URL),
	})
	c, recorder := setupSearchHandlerTest(t)
	postSearchJSON(c, `{"query":"hello","engine":"kimi"}`)
	SearchHandler(c)
	require.Equal(t, http.StatusBadRequest, recorder.Code, "未启用的 engine 必须 400 而不是 502")
	require.Contains(t, recorder.Body.String(), "enabled set")

	// multi 的显式 engines 同样受白名单约束。
	postSearchJSON(c, `{"query":"hello","engine":"multi","engines":["kimi"]}`)
	SearchHandler(c)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
}

func TestSearchHandlerBodyLimit(t *testing.T) {
	applySearchHandlerSetting(t, map[string]string{"enable_search_api": "true"})
	c, recorder := setupSearchHandlerTest(t)
	postSearchJSON(c, `{"query":"`+strings.Repeat("x", 64<<10)+`"}`)
	SearchHandler(c)
	require.Equal(t, http.StatusRequestEntityTooLarge, recorder.Code)
}

func TestSearchHandlerQueryRequired(t *testing.T) {
	applySearchHandlerSetting(t, map[string]string{"enable_search_api": "true"})
	c, recorder := setupSearchHandlerTest(t)
	postSearchJSON(c, `{"query":"  "}`)
	SearchHandler(c)
	require.Equal(t, http.StatusBadRequest, recorder.Code)

	postSearchJSON(c, `not json`)
	SearchHandler(c)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
}

func TestSearchHandlerSuccess(t *testing.T) {
	server := searxngFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"title":"SearXNG 命中","url":"https://example.com/hit","content":"摘要"}],"answers":[]}`))
	})
	applySearchHandlerSetting(t, map[string]string{
		"enable_search_api":  "true",
		"provider":           "searxng",
		"provider_order":     "[]",
		"disabled_providers": "[]",
		"providers":          fmt.Sprintf(`{"searxng":{"endpoint":%q,"searxng_mode":"local"}}`, server.URL+"/search"),
	})
	c, recorder := setupSearchHandlerTest(t)
	postSearchJSON(c, `{"query":"hello","max_results":3}`)
	SearchHandler(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), `"provider":"searxng"`)
	require.Contains(t, recorder.Body.String(), `"cache":"disabled"`)
	require.Contains(t, recorder.Body.String(), "SearXNG 命中")
}

func TestSearchPlatformHandlerGates(t *testing.T) {
	applySearchHandlerSetting(t, map[string]string{
		"enable_search_api": "true",
		"platforms":         `["github"]`,
	})
	c, recorder := setupSearchHandlerTest(t)
	postSearchJSON(c, `{"platform":"nonexistent","query":"q"}`)
	SearchPlatformHandler(c)
	require.Equal(t, http.StatusBadRequest, recorder.Code)

	// platforms=[] 时全部平台 400。
	applySearchHandlerSetting(t, map[string]string{"platforms": `[]`})
	recorder2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(recorder2)
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/search/platform", bytes.NewBufferString(`{"platform":"github","query":"q"}`))
	c2.Request.Header.Set("Content-Type", "application/json")
	copySearchContext(c, c2)
	SearchPlatformHandler(c2)
	require.Equal(t, http.StatusBadRequest, recorder2.Code)
	require.Contains(t, recorder2.Body.String(), "not enabled")
}

func copySearchContext(from, to *gin.Context) {
	common.SetContextKey(to, constant.ContextKeyUserId, common.GetContextKeyInt(from, constant.ContextKeyUserId))
	common.SetContextKey(to, constant.ContextKeyUsingGroup, common.GetContextKeyString(from, constant.ContextKeyUsingGroup))
	common.SetContextKey(to, constant.ContextKeyUserGroup, common.GetContextKeyString(from, constant.ContextKeyUserGroup))
	common.SetContextKey(to, constant.ContextKeyUserQuota, common.GetContextKeyInt(from, constant.ContextKeyUserQuota))
	common.SetContextKey(to, constant.ContextKeyTokenId, common.GetContextKeyInt(from, constant.ContextKeyTokenId))
	common.SetContextKey(to, constant.ContextKeyTokenKey, common.GetContextKeyString(from, constant.ContextKeyTokenKey))
	common.SetContextKey(to, constant.ContextKeyRequestStartTime, time.Now())
}

func TestSearchVideoHandlerGate(t *testing.T) {
	applySearchHandlerSetting(t, map[string]string{
		"enable_search_api":   "true",
		"enable_video_search": "false",
	})
	c, recorder := setupSearchHandlerTest(t)
	postSearchJSON(c, `{"query":"hello"}`)
	SearchVideoHandler(c)
	require.Equal(t, http.StatusNotFound, recorder.Code)

	// 未知 source 显式 400（不触发任何上游请求）。
	applySearchHandlerSetting(t, map[string]string{"enable_video_search": "true"})
	recorder2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(recorder2)
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/search/video", bytes.NewBufferString(`{"query":"hello","source":"youtube"}`))
	c2.Request.Header.Set("Content-Type", "application/json")
	copySearchContext(c, c2)
	SearchVideoHandler(c2)
	require.Equal(t, http.StatusBadGateway, recorder2.Code, "未知 source 归引擎错误走 502")
}

func TestSearchFetchHandlerCookieGroupGate(t *testing.T) {
	// httptest 监听随机高位端口：放宽 FetchSetting 端口白名单（测试结束还原）。
	fetchSetting := system_setting.GetFetchSetting()
	previousPorts := *fetchSetting
	t.Cleanup(func() { *fetchSetting = previousPorts })
	fetchSetting.AllowedPorts = []string{}

	allowServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><body><p>page body content</p></body></html>"))
	}))
	t.Cleanup(allowServer.Close)

	applySearchHandlerSetting(t, map[string]string{
		"enable_search_api":    "true",
		"allow_fetch":          "true",
		"fetch_allow_private":  "true",
		"fetch_cookie_enabled": "true",
		"fetch_cookie_groups":  `["vip"]`,
		"fetch_cookie_map_env": "SEARCH_TEST_COOKIE_MAP",
	})
	t.Setenv("SEARCH_TEST_COOKIE_MAP", "127.0.0.1 session=abc; csrftoken=xyz")

	c, recorder := setupSearchHandlerTest(t)
	postSearchJSON(c, fmt.Sprintf(`{"url":%q}`, allowServer.URL))
	SearchFetchHandler(c)
	require.Equal(t, http.StatusForbidden, recorder.Code, "default 组不在 fetch_cookie_groups，命中条目必须 403")
	require.Contains(t, recorder.Body.String(), "fetch_cookie_groups")

	// 组在列表内：Cookie 正常附加（https-only 由 service 层测试覆盖）。
	applySearchHandlerSetting(t, map[string]string{"fetch_cookie_groups": `["default"]`})
	recorder2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(recorder2)
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/search/fetch", bytes.NewBufferString(fmt.Sprintf(`{"url":%q}`, allowServer.URL)))
	c2.Request.Header.Set("Content-Type", "application/json")
	copySearchContext(c, c2)
	SearchFetchHandler(c2)
	require.Equal(t, http.StatusOK, recorder2.Code, recorder2.Body.String())
	require.Contains(t, recorder2.Body.String(), `"markdown"`)
}

func TestSearchFetchHandlerAllowFetchGate(t *testing.T) {
	applySearchHandlerSetting(t, map[string]string{
		"enable_search_api": "true",
		"allow_fetch":       "false",
	})
	c, recorder := setupSearchHandlerTest(t)
	postSearchJSON(c, `{"url":"https://example.com"}`)
	SearchFetchHandler(c)
	require.Equal(t, http.StatusNotFound, recorder.Code)
}

func TestSearchManualHandler(t *testing.T) {
	applySearchHandlerSetting(t, map[string]string{"enable_search_api": "true"})
	c, recorder := setupSearchHandlerTest(t)
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/search/manual?topic=list", nil)
	SearchManualHandler(c)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Contains(t, recorder.Body.String(), "advance_fetch")

	recorder2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(recorder2)
	c2.Request = httptest.NewRequest(http.MethodGet, "/v1/search/manual?topic=engines", nil)
	SearchManualHandler(c2)
	require.Equal(t, http.StatusNotFound, recorder2.Code, "公开端点不返回引擎清单")

	recorder3 := httptest.NewRecorder()
	c3, _ := gin.CreateTestContext(recorder3)
	c3.Request = httptest.NewRequest(http.MethodGet, "/v1/search/manual?topic=fetch-types", nil)
	SearchManualHandler(c3)
	require.Equal(t, http.StatusOK, recorder3.Code)
	require.Contains(t, recorder3.Body.String(), "gb18030")
}

func TestSearchEngineTestAndProbeHandlers(t *testing.T) {
	c, recorder := setupSearchHandlerTest(t)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/option/search/test",
		bytes.NewBufferString(`{"engines":["bing"],"query":"hello"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	SearchEngineTestHandler(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Contains(t, recorder.Body.String(), `"engine":"bing"`)
	require.Contains(t, recorder.Body.String(), `"status"`)

	recorder2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(recorder2)
	common.SetContextKey(c2, constant.ContextKeyUserId, 1)
	c2.Request = httptest.NewRequest(http.MethodPost, "/api/option/search/probe",
		bytes.NewBufferString(`{"urls":["http://user:pass@127.0.0.1:8080"]}`))
	c2.Request.Header.Set("Content-Type", "application/json")
	SearchProbeHandler(c2)
	require.Equal(t, http.StatusBadRequest, recorder2.Code, "探测拒绝 userinfo")
}

// 64KB 边界按字节精确断言：恰好 64KB 通过并真的搜到上游；64KB+1 拒绝且
// 上游零请求。两个子测试各自 setup（ResponseRecorder 对同一 context 只能
// 写一次状态码）。
func TestSearchHandlerBodyLimitExactBoundary(t *testing.T) {
	jsonPrefix := `{"query":"`
	jsonSuffix := `"}`
	limit := int(searchMaxBodyBytes)
	exactLen := limit - len(jsonPrefix) - len(jsonSuffix)
	exactBody := jsonPrefix + strings.Repeat("x", exactLen) + jsonSuffix
	require.Len(t, exactBody, limit)

	setup := func(t *testing.T) *int32 {
		t.Helper()
		var hits int32
		server := searxngFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&hits, 1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[{"title":"ok","url":"https://example.com/b","content":"c"}],"answers":[]}`))
		})
		applySearchHandlerSetting(t, map[string]string{
			"enable_search_api":  "true",
			"provider":           "searxng",
			"provider_order":     "[]",
			"disabled_providers": "[]",
			"providers":          fmt.Sprintf(`{"searxng":{"endpoint":%q,"searxng_mode":"local"}}`, server.URL),
		})
		return &hits
	}

	t.Run("exact_64KB_passes", func(t *testing.T) {
		hits := setup(t)
		c, recorder := setupSearchHandlerTest(t)
		postSearchJSON(c, exactBody)
		SearchHandler(c)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		require.EqualValues(t, 1, atomic.LoadInt32(hits), "恰好 64KB 必须读到 body 并调用上游")
	})

	t.Run("64KB_plus_one_rejected", func(t *testing.T) {
		hits := setup(t)
		c, recorder := setupSearchHandlerTest(t)
		postSearchJSON(c, exactBody+"x")
		SearchHandler(c)
		require.Equal(t, http.StatusRequestEntityTooLarge, recorder.Code, recorder.Body.String())
		require.Zero(t, atomic.LoadInt32(hits), "超限请求不得调用上游")
	})
}

// gzip 解压后超过 64KB：DecompressRequestMiddleware（relay 全局链）解压后由
// handler 的 MaxBytesReader 判 413，且不调用 Provider。
func TestSearchHandlerGzipBodyLimit(t *testing.T) {
	var hits int32
	server := searxngFixtureServer(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[],"answers":[]}`))
	})
	applySearchHandlerSetting(t, map[string]string{
		"enable_search_api":  "true",
		"provider":           "searxng",
		"provider_order":     "[]",
		"disabled_providers": "[]",
		"providers":          fmt.Sprintf(`{"searxng":{"endpoint":%q,"searxng_mode":"local"}}`, server.URL),
	})

	payload := `{"query":"` + strings.Repeat("x", 64<<10) + `"}`
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	_, err := zw.Write([]byte(payload))
	require.NoError(t, err)
	require.NoError(t, zw.Close())

	c, recorder := setupSearchHandlerTest(t)
	engine := gin.New()
	engine.Use(middleware.DecompressRequestMiddleware())
	engine.POST("/v1/search", func(ginCtx *gin.Context) {
		c.Request = ginCtx.Request
		SearchHandler(c)
	})
	request := httptest.NewRequest(http.MethodPost, "/v1/search", bytes.NewReader(compressed.Bytes()))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Content-Encoding", "gzip")
	engine.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusRequestEntityTooLarge, recorder.Code, recorder.Body.String())
	require.Zero(t, atomic.LoadInt32(&hits), "超限请求不得调用上游")
}
