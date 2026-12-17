package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 通道 D/A 的搜索端点限流（mark SW）必须独立于后台搜索限流（mark SR）：
// 同一用户耗尽一侧预算不影响另一侧。
func TestSearchEndpointRateLimitIndependentOfSearchRateLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)

	originalRedisEnabled := common.RedisEnabled
	originalEnable := common.SearchRateLimitEnable
	originalSRNum := common.SearchRateLimitNum
	originalSRDuration := common.SearchRateLimitDuration
	originalSWNum := common.SearchEndpointRateLimitNum
	originalSWDuration := common.SearchEndpointRateLimitDuration
	originalLimiter := inMemoryRateLimiter

	common.RedisEnabled = false
	common.SearchRateLimitEnable = true
	common.SearchRateLimitNum = 1
	common.SearchRateLimitDuration = 60
	common.SearchEndpointRateLimitNum = 1
	common.SearchEndpointRateLimitDuration = 60
	inMemoryRateLimiter = &common.InMemoryRateLimiter{}

	t.Cleanup(func() {
		common.RedisEnabled = originalRedisEnabled
		common.SearchRateLimitEnable = originalEnable
		common.SearchRateLimitNum = originalSRNum
		common.SearchRateLimitDuration = originalSRDuration
		common.SearchEndpointRateLimitNum = originalSWNum
		common.SearchEndpointRateLimitDuration = originalSWDuration
		inMemoryRateLimiter = originalLimiter
	})

	router := gin.New()
	withUser := func(c *gin.Context) {
		c.Set("id", 41)
		c.Next()
	}
	ok := func(c *gin.Context) { c.Status(http.StatusOK) }
	router.POST("/v1/search", withUser, SearchEndpointRateLimit(), ok)
	router.GET("/api/token/search", withUser, SearchRateLimit(), ok)

	hit := func(method, path string) int {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(method, path, nil))
		return recorder.Code
	}

	require.Equal(t, http.StatusOK, hit(http.MethodPost, "/v1/search"))
	require.Equal(t, http.StatusTooManyRequests, hit(http.MethodPost, "/v1/search"))

	// SW 已超限，但 SR 预算未被消耗：后台搜索仍放行一次
	require.Equal(t, http.StatusOK, hit(http.MethodGet, "/api/token/search"))
	require.Equal(t, http.StatusTooManyRequests, hit(http.MethodGet, "/api/token/search"))
}

// SEARCH_RATE_LIMIT_ENABLE=false 时整体放行：SearchEndpointRateLimit 返回
// defNext，即使窗口内计数已满（用新 router 验证关闭语义，因为 limiter 在
// 路由构造时固化）。
func TestSearchEndpointRateLimitDisabledFollowsSearchRateLimitSwitch(t *testing.T) {
	gin.SetMode(gin.TestMode)

	originalRedisEnabled := common.RedisEnabled
	originalEnable := common.SearchRateLimitEnable
	originalSWNum := common.SearchEndpointRateLimitNum
	originalSWDuration := common.SearchEndpointRateLimitDuration
	originalLimiter := inMemoryRateLimiter

	common.RedisEnabled = false
	common.SearchRateLimitEnable = false
	common.SearchEndpointRateLimitNum = 1
	common.SearchEndpointRateLimitDuration = 60
	inMemoryRateLimiter = &common.InMemoryRateLimiter{}

	t.Cleanup(func() {
		common.RedisEnabled = originalRedisEnabled
		common.SearchRateLimitEnable = originalEnable
		common.SearchEndpointRateLimitNum = originalSWNum
		common.SearchEndpointRateLimitDuration = originalSWDuration
		inMemoryRateLimiter = originalLimiter
	})

	router := gin.New()
	withUser := func(c *gin.Context) {
		c.Set("id", 42)
		c.Next()
	}
	ok := func(c *gin.Context) { c.Status(http.StatusOK) }
	router.POST("/v1/search", withUser, SearchEndpointRateLimit(), ok)

	for i := 0; i < 3; i++ {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/v1/search", nil))
		require.Equal(t, http.StatusOK, recorder.Code, "关闭搜索限流时必须放行")
	}
}
