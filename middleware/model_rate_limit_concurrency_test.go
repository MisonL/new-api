package middleware

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func setupModelRateLimitConcurrency(t *testing.T, total, success int) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)

	originalEnabled := setting.ModelRequestRateLimitEnabled
	originalDuration := setting.ModelRequestRateLimitDurationMinutes
	originalCount := setting.ModelRequestRateLimitCount
	originalSuccess := setting.ModelRequestRateLimitSuccessCount
	originalRedis := common.RedisEnabled
	originalRDB := common.RDB
	t.Cleanup(func() {
		setting.ModelRequestRateLimitEnabled = originalEnabled
		setting.ModelRequestRateLimitDurationMinutes = originalDuration
		setting.ModelRequestRateLimitCount = originalCount
		setting.ModelRequestRateLimitSuccessCount = originalSuccess
		common.RedisEnabled = originalRedis
		common.RDB = originalRDB
	})
	setting.ModelRequestRateLimitEnabled = true
	setting.ModelRequestRateLimitDurationMinutes = 5
	setting.ModelRequestRateLimitCount = total
	setting.ModelRequestRateLimitSuccessCount = success
	common.RedisEnabled = false
	common.RDB = nil

	// 内存限流器的 store 是进程级单例：每个用例用独立用户，并换一个全新的
	// 限流器实例（同包其他用例会整体替换 inMemoryRateLimiter），避免与其他
	// 用例的计数器串味。
	userID := int(987600000 + timeSeq())
	previousLimiter := inMemoryRateLimiter
	inMemoryRateLimiter = &common.InMemoryRateLimiter{}
	t.Cleanup(func() { inMemoryRateLimiter = previousLimiter })
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("id", userID)
		c.Next()
	})
	router.Use(ModelRequestRateLimit())
	router.POST("/ok", func(c *gin.Context) {
		// 拉大"预检通过"与"记录成功"之间的窗口：真实请求耗时远长于这里，
		// 窗口越大，预检与记录之间的计数缺口越容易被并发请求穿透。
		time.Sleep(5 * time.Millisecond)
		c.Status(http.StatusOK)
	})
	return router
}

var rateLimitSeq int32

func timeSeq() int32 { return atomic.AddInt32(&rateLimitSeq, 1) }

// 成功配额（totalMaxCount=0）下，并发请求必须严格放行 successMaxCount 个。
// 实现是 Allow 预检 + 请求结束后 Request 记录：两个阶段之间若没有任何互斥，
// 一批并发请求会同时看到"未满"并全部通过。
func TestMemoryModelRateLimitSuccessQuotaIsAtomicUnderConcurrency(t *testing.T) {
	const maxSuccess = 3
	router := setupModelRateLimitConcurrency(t, 0, maxSuccess)

	const concurrency = 16
	var allowed int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/ok", nil)
			request.RemoteAddr = fmt.Sprintf("10.9.0.%d:1234", timeSeq()%250+1)
			<-start
			router.ServeHTTP(recorder, request)
			if recorder.Code == http.StatusOK {
				atomic.AddInt32(&allowed, 1)
			}
		}()
	}
	close(start)
	wg.Wait()

	require.EqualValues(t, maxSuccess, atomic.LoadInt32(&allowed),
		"并发成功请求不得超发成功配额")
}

// 总请求配额（totalMaxCount>0）下，并发请求也必须严格放行 totalMaxCount 个。
func TestMemoryModelRateLimitTotalQuotaIsAtomicUnderConcurrency(t *testing.T) {
	const maxTotal = 3
	router := setupModelRateLimitConcurrency(t, maxTotal, 0)

	const concurrency = 16
	var allowed int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/ok", nil)
			request.RemoteAddr = fmt.Sprintf("10.8.0.%d:1234", timeSeq()%250+1)
			<-start
			router.ServeHTTP(recorder, request)
			if recorder.Code == http.StatusOK {
				atomic.AddInt32(&allowed, 1)
			}
		}()
	}
	close(start)
	wg.Wait()

	require.EqualValues(t, maxTotal, atomic.LoadInt32(&allowed),
		"并发请求不得超发总请求配额")
}

// Redis 版成功配额同样有"预检 LLen 与记录 LPush 分离"的缺口：预检只看记账，
// 并发请求在一批成功请求落账前都会看到未满并放行。
func TestRedisModelRateLimitSuccessQuotaIsAtomicUnderConcurrency(t *testing.T) {
	server, client := setupRateLimitRedis(t)
	gin.SetMode(gin.TestMode)
	_ = server
	userID := fmt.Sprint(790000 + timeSeq())

	const maxSuccess = 3
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("id", 1); c.Next() })
	router.Use(redisRateLimitHandler(userID, 300, 0, maxSuccess))
	router.POST("/ok", func(c *gin.Context) {
		time.Sleep(5 * time.Millisecond)
		c.Status(http.StatusOK)
	})

	var allowed int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/ok", nil)
			<-start
			router.ServeHTTP(recorder, request)
			if recorder.Code == http.StatusOK {
				atomic.AddInt32(&allowed, 1)
			}
		}()
	}
	close(start)
	wg.Wait()

	key := fmt.Sprintf("rateLimit:%s:%s", ModelRequestRateLimitSuccessCountMark, userID)
	length, err := client.LLen(context.Background(), key).Result()
	require.NoError(t, err)
	require.LessOrEqual(t, length, int64(maxSuccess), "记账列表不得超过阈值")
	require.EqualValues(t, maxSuccess, atomic.LoadInt32(&allowed),
		"并发成功请求不得超发成功配额")
}
