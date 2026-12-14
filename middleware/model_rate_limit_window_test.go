package middleware

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 窗口过期分支此前在 miniredis 下从未被执行过：脚本用 os.time 解析条目，
// 而 miniredis 的 Lua 沙箱没有 os.time，任何一次真实解析都会报错。
// 改成 UTC 定宽 RFC3339 的字典序比较后，该分支第一次可以被测试覆盖：
// 窗口之外的旧条目不得占用成功配额，窗口之内的条目必须占用。
func TestRedisSuccessQuotaWindowBoundary(t *testing.T) {
	_, client := setupRateLimitRedis(t)
	gin.SetMode(gin.TestMode)

	userID := fmt.Sprint(791000 + timeSeq())
	subject := userID
	key := fmt.Sprintf("rateLimit:%s:%s", ModelRequestRateLimitSuccessCountMark, subject)

	runRequest := func() int {
		router := gin.New()
		router.Use(func(c *gin.Context) { c.Set("id", 1); c.Next() })
		router.Use(redisRateLimitHandler(subject, 300, 0, 1)) // 5 分钟窗口，成功配额 1
		router.POST("/ok", func(c *gin.Context) { c.Status(http.StatusOK) })
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/ok", nil)
		router.ServeHTTP(recorder, request)
		return recorder.Code
	}

	now := time.Now().UTC()
	pushEntry := func(at time.Time) {
		require.NoError(t, client.LPush(context.Background(), key, at.Format(timeFormat)).Err())
		require.NoError(t, client.Expire(context.Background(), key, time.Hour).Err())
	}

	// 窗口外旧条目（10 分钟前）不占配额：请求必须放行，且成功落账。
	pushEntry(now.Add(-10 * time.Minute))
	require.Equal(t, http.StatusOK, runRequest(), "窗口之外的旧条目不得占用成功配额")

	// 上一次请求成功落账后，配额已满：新请求必须被拒。
	require.Equal(t, http.StatusTooManyRequests, runRequest(), "窗口内的落账条目必须占用配额")

	// 清空后放入窗口内但更早的条目（1 分钟前），同样占用配额：拒绝。
	require.NoError(t, client.Del(context.Background(), key).Err())
	pushEntry(now.Add(-1 * time.Minute))
	require.Equal(t, http.StatusTooManyRequests, runRequest(), "窗口之内的条目必须占用配额")
}
