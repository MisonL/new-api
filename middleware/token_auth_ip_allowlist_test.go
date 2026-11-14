package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// TokenAuthReadOnly 只读校验 key 与用户状态，但 IP 白名单是令牌持有者的
// 访问边界，不能因为只读就跳过：否则设置白名单的 key 仍可从任意地址读取
// 用量与日志。
func TestAbortIfTokenIPRestrictedRejectsOutsideAllowlist(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/usage/token/", nil)
	c.Request.RemoteAddr = "198.51.100.7:1234"

	allowIps := "203.0.113.9\n10.0.0.0/8"
	if abort := abortIfTokenIPRestricted(c, &model.Token{AllowIps: &allowIps}); !abort {
		t.Fatal("a token with an IP allowlist must reject clients outside it")
	}
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", recorder.Code)
	}
	if !c.IsAborted() {
		t.Fatal("a rejected request must be aborted")
	}
}

func TestAbortIfTokenIPRestrictedAllowsListedClient(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/usage/token/", nil)
	c.Request.RemoteAddr = "10.1.2.3:1234"

	allowIps := "203.0.113.9\n10.0.0.0/8"
	if abort := abortIfTokenIPRestricted(c, &model.Token{AllowIps: &allowIps}); abort {
		t.Fatal("a client inside the allowlist must pass")
	}
	if c.IsAborted() {
		t.Fatal("an allowed request must not be aborted")
	}
}

func TestAbortIfTokenIPRestrictedIgnoresEmptyAllowlist(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/usage/token/", nil)
	c.Request.RemoteAddr = "198.51.100.7:1234"

	if abort := abortIfTokenIPRestricted(c, &model.Token{}); abort {
		t.Fatal("a token without IP restrictions must be passed through")
	}
	if c.IsAborted() {
		t.Fatal("an unrestricted token must not be aborted")
	}
}
