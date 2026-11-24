package controller

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	passkeysvc "github.com/QuantumNous/new-api/service/passkey"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 第一因素登录（PasskeyLoginFinish）已经拒绝同一挑战重放；step-up 验证
// （PasskeyVerifyFinish）走同一套 cookie store 与同一份签名语义，缺这个检查
// 就能用「已成功用过一次」的 assertion 反复刷新安全验证窗口（凭据操作、渠道
// key 查看都依赖它）。
func TestPasskeyVerifyFinishRejectsReplayedChallenge(t *testing.T) {
	setupPasskeyRegistrationGateTest(t)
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

	seedPasskeyGateUser(t, 7101, false, true)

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

	store := cookie.NewStore([]byte("passkey-verify-replay-secret"))
	router := gin.New()
	router.Use(sessions.Sessions("session", store))
	router.GET("/prepare", func(c *gin.Context) {
		session := sessions.Default(c)
		session.Set("id", 7101)
		session.Set(passkeysvc.VerifySessionKey, `{"challenge":"verify-replayed-challenge"}`)
		require.NoError(t, session.Save())
		require.NoError(t, passkeysvc.MarkSessionChallengeConsumed(c, "verify-replayed-challenge"))
		c.Status(http.StatusOK)
	})
	router.POST("/finish", PasskeyVerifyFinish)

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
	require.False(t, result.Success, "重放的 step-up 挑战必须被拒绝: %s", finishRecorder.Body.String())
	require.Contains(t, result.Message, "挑战已被使用")
}
