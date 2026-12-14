package controller

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	passkeysvc "github.com/QuantumNous/new-api/service/passkey"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// cookie store 的挑战由客户端持有，PopSessionData 只是让响应删掉该键；截获的
// 旧 Cookie 里挑战仍完整。平台认证器签名计数常为 0（双零不触发克隆警告），
// 同一份 assertion 配上旧 Cookie 就能反复完成第一因素。完成接口必须在调用
// 验证逻辑之前拒绝已被同一挑战消费过的请求。
func TestPasskeyLoginFinishRejectsReplayedChallenge(t *testing.T) {
	setupPasskeyRegistrationGateTest(t)
	// 通过配置管理器打开 Passkey（读取走锁内快照，直接改 getter 返回的副本无效）。
	previous := system_setting.PasskeySettingsSnapshot()
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.Update("passkey", map[string]string{
			"enabled":               strconv.FormatBool(previous.Enabled),
			"origins":               previous.Origins,
			"rp_id":                 previous.RPID,
			"allow_insecure_origin": strconv.FormatBool(previous.AllowInsecureOrigin),
		}))
	})
	require.NoError(t, config.GlobalConfig.Update("passkey", map[string]string{
		"enabled":               "true",
		"origins":               "http://localhost:3000",
		"rp_id":                 "localhost",
		"allow_insecure_origin": "true",
	}))

	// 浏览器对同名 Cookie 取最后一个 Set-Cookie；测试也必须复现这一点，
	// 否则会把两次 Save 产生的旧 Cookie 一起发回去，读到的是旧会话。
	latestCookies := func(cookies []*http.Cookie) []*http.Cookie {
		byName := make(map[string]*http.Cookie, len(cookies))
		order := make([]string, 0, len(cookies))
		for _, ck := range cookies {
			if _, ok := byName[ck.Name]; !ok {
				order = append(order, ck.Name)
			}
			byName[ck.Name] = ck
		}
		out := make([]*http.Cookie, 0, len(order))
		for _, name := range order {
			out = append(out, byName[name])
		}
		return out
	}

	store := cookie.NewStore([]byte("passkey-replay-test-secret"))
	router := gin.New()
	router.Use(sessions.Sessions("session", store))
	router.GET("/prepare", func(c *gin.Context) {
		session := sessions.Default(c)
		session.Set(passkeysvc.LoginSessionKey, `{"challenge":"replayed-challenge"}`)
		require.NoError(t, session.Save())
		require.NoError(t, passkeysvc.MarkSessionChallengeConsumed(c, "replayed-challenge"))
		c.Status(http.StatusOK)
	})
	router.POST("/finish", PasskeyLoginFinish)

	// prepare 同时写入了挑战与「已消费」标记，等价于「同一挑战成功完成后，
	// 攻击者拿着完成前那份 Cookie 重放」。
	prepareRecorder := httptest.NewRecorder()
	prepareRequest := httptest.NewRequest(http.MethodGet, "/prepare", nil)
	prepareRequest.Host = "localhost:3000"
	router.ServeHTTP(prepareRecorder, prepareRequest)
	require.NotEmpty(t, prepareRecorder.Result().Cookies())

	finishReq := httptest.NewRequest(http.MethodPost, "/finish", nil)
	finishReq.Host = "localhost:3000"
	for _, ck := range latestCookies(prepareRecorder.Result().Cookies()) {
		finishReq.AddCookie(ck)
	}
	finishRecorder := httptest.NewRecorder()
	router.ServeHTTP(finishRecorder, finishReq)

	var result struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.UnmarshalJsonStr(finishRecorder.Body.String(), &result))
	require.False(t, result.Success, "a replayed challenge must be rejected: %s", finishRecorder.Body.String())
	require.Contains(t, result.Message, "挑战已被使用")

	var bound int64
	require.NoError(t, model.DB.Model(&model.PasskeyCredential{}).Count(&bound).Error)
	require.Zero(t, bound, "the replayed request must not reach credential persistence")
}
