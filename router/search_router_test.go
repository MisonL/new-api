// 搜索路由注册与中间件链测试：通道 D（/v1/search*）与通道 A（/coding/v1/*、
// /v1/alpha/search、/v1/code/sessions/:sessionId/worker/*）TokenAuth 先行
// （无 token 401），路由集合固定，且这些路径不会落到 SPA fallback。
package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSearchRoutesReachTokenAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	SetSearchRouter(engine)

	cases := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/v1/search"},
		{http.MethodPost, "/v1/search/platform"},
		{http.MethodPost, "/v1/search/video"},
		{http.MethodPost, "/v1/search/fetch"},
		{http.MethodGet, "/v1/search/manual"},
		{http.MethodPost, "/coding/v1/search"},
		{http.MethodPost, "/coding/v1/fetch"},
		{http.MethodPost, "/v1/alpha/search"},
		{http.MethodPost, "/v1/code/sessions/sess-1/worker/web-search"},
		{http.MethodPost, "/v1/code/sessions/sess-1/worker/web-fetch"},
	}
	for _, tc := range cases {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(tc.method, tc.path, nil)
		engine.ServeHTTP(recorder, request)
		require.Equal(t, http.StatusUnauthorized, recorder.Code, "%s %s 必须被 TokenAuth 拦截", tc.method, tc.path)
	}
}

func TestSearchRouteSetIsExact(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	SetSearchRouter(engine)

	seen := map[string]bool{}
	for _, route := range engine.Routes() {
		seen[route.Method+" "+route.Path] = true
	}
	for _, want := range []string{
		"POST /v1/search",
		"POST /v1/search/platform",
		"POST /v1/search/video",
		"POST /v1/search/fetch",
		"GET /v1/search/manual",
		"POST /coding/v1/search",
		"POST /coding/v1/fetch",
		"POST /v1/alpha/search",
		"POST /v1/code/sessions/:sessionId/worker/web-search",
		"POST /v1/code/sessions/:sessionId/worker/web-fetch",
	} {
		require.True(t, seen[want], "缺少路由 %s", want)
	}
	require.Len(t, seen, 10, "搜索路由集合必须恰好 10 条（通道 D 5 条 + 通道 A 5 条）")
}

func TestSearchPathsAreRelayNotFoundFamily(t *testing.T) {
	// 未注册的 /v1/search*、/coding* 路径（例如拼错的子路径）必须走 relay 404
	// JSON，而不是 SPA HTML。
	require.True(t, isRelayNotFoundPath("/v1/search/typo"))
	require.True(t, isRelayNotFoundPath("/coding/v1/typo"))
	require.True(t, isRelayNotFoundPath("/v1/alpha/typo"))
	require.True(t, isRelayNotFoundPath("/v1/code/sessions/x/worker/typo"))
}
