package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

type loginHardeningResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

func newLoginHardeningRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(sessions.Sessions("session", cookie.NewStore([]byte("login-hardening-test-secret"))))
	router.POST("/api/user/login", Login)
	return router
}

func postLoginViaRouter(t *testing.T, router *gin.Engine, username, password, origin, secFetchSite string) loginHardeningResponse {
	t.Helper()
	body, err := common.Marshal(map[string]string{"username": username, "password": password})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/user/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Host = "api.example"
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if secFetchSite != "" {
		req.Header.Set("Sec-Fetch-Site", secFetchSite)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	var response loginHardeningResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	return response
}

// 按用户名累计失败次数：达到阈值后进入冷却，冷却期内正确密码同样被拒，
// 冷却结束自动解锁；正常用户不会被永久封号。
func TestLoginPerUserFailureLimit(t *testing.T) {
	setupCustomOAuthJWTControllerTestDB(t)
	router := newLoginHardeningRouter()

	password := "limit-test-password"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	require.NoError(t, err)
	user := &model.User{Username: "limit-user", Password: string(hash), Status: common.UserStatusEnabled, Role: common.RoleCommonUser}
	require.NoError(t, model.DB.Create(user).Error)

	limiter := newLoginAttemptTracker()
	now := time.Unix(1700000000, 0)
	limiter.now = func() time.Time { return now }
	previous := loginAttempts
	loginAttempts = limiter
	t.Cleanup(func() { loginAttempts = previous })

	for i := 0; i < loginFailureMax; i++ {
		require.False(t, postLoginViaRouter(t, router, "limit-user", "wrong-password", "", "").Success,
			"第 %d 次失败应被拒绝", i+1)
	}
	require.False(t, postLoginViaRouter(t, router, "limit-user", password, "", "").Success,
		"冷却期内正确密码也应被拒绝，文案与普通失败一致")

	now = now.Add(loginFailureWindow + time.Second)
	require.True(t, postLoginViaRouter(t, router, "limit-user", password, "", "").Success,
		"冷却结束后必须自动解锁")
	require.NotContains(t, limiter.failures, "limit-user", "成功登录清零失败计数")
}

// 登录 CSRF 防线：跨站 Origin 在进入密码校验之前被拒绝，即便密码正确
// 也不得签发会话；Sec-Fetch-Site 声明 cross-site 时同样拒绝，防止把
// Origin 头剥掉后冒充非浏览器客户端。
func TestLoginRejectsCrossOrigin(t *testing.T) {
	setupCustomOAuthJWTControllerTestDB(t)
	router := newLoginHardeningRouter()

	password := "origin-test-password"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	require.NoError(t, err)
	user := &model.User{Username: "origin-user", Password: string(hash), Status: common.UserStatusEnabled, Role: common.RoleCommonUser}
	require.NoError(t, model.DB.Create(user).Error)

	// 直接对判定函数钉住同站口径：同主机；loopback 家族跨端口（桌面端
	// WebView、本机多端口部署）；非浏览器无 Origin。
	require.True(t, loginOriginAllowed("", "http://api.example"))
	require.True(t, loginOriginAllowed("http://api.example", "http://api.example"))
	require.True(t, loginOriginAllowed("http://127.0.0.1:5176", "http://127.0.0.1:3001"), "loopback 跨端口不按跨站处理")
	require.True(t, loginOriginAllowed("http://tauri.localhost", "http://127.0.0.1:3001"), "旧桌面 WebView 的 *.localhost 来源")
	require.False(t, loginOriginAllowed("http://evil.example", "http://api.example"))
	require.False(t, loginOriginAllowed("https://api.example", "http://api.example"), "协议不同不能算同源")
	require.False(t, loginOriginAllowed("null", "http://api.example"), "sandboxed iframe 的 null 来源必须拒绝")

	recorder := postLoginViaRouter(t, router, "origin-user", password, "http://evil.example", "")
	require.False(t, recorder.Success)
	require.Equal(t, "跨站登录请求被拒绝", recorder.Message, "跨站请求不得签发会话")

	rejected := postLoginViaRouter(t, router, "origin-user", password, "", "cross-site")
	require.False(t, rejected.Success, "Sec-Fetch-Site: cross-site 必须拒绝")

	require.True(t, postLoginViaRouter(t, router, "origin-user", password, "http://api.example", "").Success,
		"同站来源正常登录")
}

// 持续更换用户名的失败登录不能把内存无限撑大：tracker 必须有上界，并在
// 窗口过期后回收条目。
func TestLoginAttemptTrackerBoundsEntryCount(t *testing.T) {
	tracker := newLoginAttemptTracker()
	fixed := time.Unix(1700000000, 0)
	tracker.now = func() time.Time { return fixed }

	for i := 0; i < loginFailureHardCap*2; i++ {
		tracker.RecordFailure("user-" + strconv.Itoa(i))
	}
	require.LessOrEqual(t, len(tracker.failures), loginFailureHardCap,
		"一次性用户名的失败记录必须有界")

	// 时间推进超过窗口后，新一次失败触发清理，过期条目全部回收。
	fixed = fixed.Add(loginFailureWindow + time.Minute)
	tracker.RecordFailure("user-after-window")
	require.LessOrEqual(t, len(tracker.failures), 1,
		"窗口过期后旧条目必须被回收")
}

// 冷却中的条目不得被容量清理提前丢弃：那会削弱账号级限速。
func TestLoginAttemptTrackerKeepsBlockedEntries(t *testing.T) {
	tracker := newLoginAttemptTracker()
	fixed := time.Unix(1700000000, 0)
	tracker.now = func() time.Time { return fixed }

	for i := 0; i < loginFailureMax; i++ {
		tracker.RecordFailure("victim")
	}
	require.False(t, tracker.Allow("victim"), "达到上限后必须冷却")

	for i := 0; i < loginFailureMaxEntries*2; i++ {
		tracker.RecordFailure("flood-" + strconv.Itoa(i))
	}
	require.False(t, tracker.Allow("victim"), "冷却中的条目不得被容量清理丢弃")
}

// 攻击者可以对每个用户名凑满失败次数使其全部进入冷却：这种洪水也必须
// 有界，否则 map 依然能被撑到无界。
func TestLoginAttemptTrackerBoundsBlockedFlood(t *testing.T) {
	tracker := newLoginAttemptTracker()
	fixed := time.Unix(1700000000, 0)
	tracker.now = func() time.Time { return fixed }

	names := loginFailureHardCap + 5000
	for i := 0; i < names; i++ {
		name := "blocked-" + strconv.Itoa(i)
		for j := 0; j < loginFailureMax; j++ {
			tracker.RecordFailure(name)
		}
	}
	require.LessOrEqual(t, len(tracker.failures), loginFailureHardCap,
		"全部处于冷却的洪水同样必须有界")
}
