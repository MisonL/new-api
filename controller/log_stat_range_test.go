package controller

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// /api/log/stat 不传时间窗时会对整张 logs 表做聚合；缺省时间窗必须收窄到一个
// 足够小、又不会被看板误伤的范围。看板（default 与 classic）总是显式传窗，
// 只有手工调用或脚本会省略。
func TestLogStatTimeRangeDefaultsToRecentWindow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/api/log/stat?type=2", nil)

	start, end, err := logStatTimeRange(c)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	now := time.Now().Unix()
	if end < now-60 || end > now+60 {
		t.Fatalf("end = %d, want ~%d", end, now)
	}
	if window := end - start; window != int64(LogStatDefaultWindow.Seconds()) {
		t.Fatalf("window = %ds, want %v", window, LogStatDefaultWindow)
	}
}

// 显式传入的时间窗必须原样使用，不能被缺省值覆盖。
func TestLogStatTimeRangeKeepsExplicitWindow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/api/log/stat?start_timestamp=100&end_timestamp=200", nil)

	start, end, err := logStatTimeRange(c)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if start != 100 || end != 200 {
		t.Fatalf("got [%d, %d], want [100, 200]", start, end)
	}
}

// 结束早于开始是调用方错误，不能静默返回空统计。
func TestLogStatTimeRangeRejectsInvertedWindow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/api/log/stat?start_timestamp=200&end_timestamp=100", nil)

	if _, _, err := logStatTimeRange(c); err == nil {
		t.Fatal("an inverted window must be rejected")
	}
}
