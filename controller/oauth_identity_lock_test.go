package controller

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 内置 OAuth 身份列（github_id 等）只有普通索引。两个不同会话并发绑定
// 同一 GitHub 账号时，双方都先读到「未占用」，再各自整行 Update 写入，
// 同一个外部身份落进两个账户；之后 FillUserByGitHubId 的 First 查询任意
// 选边，就是接管面。查重与写入必须按 (provider, provider user id) 串行化。
func TestConcurrentOAuthBindClaimsIdentityOnce(t *testing.T) {
	setupCustomOAuthJWTControllerTestDB(t)

	require.NoError(t, model.DB.Create(&model.User{
		Id: 9801, Username: "gh-bind-a", AffCode: "gh-bind-a-aff", Password: "test-password",
		Group: "default", Status: common.UserStatusEnabled,
	}).Error)
	require.NoError(t, model.DB.Create(&model.User{
		Id: 9802, Username: "gh-bind-b", AffCode: "gh-bind-b-aff", Password: "test-password",
		Group: "default", Status: common.UserStatusEnabled,
	}).Error)

	provider := &oauth.GitHubProvider{}
	const identity = "88001234"

	newCtx := func(sessionUserID int) *gin.Context {
		_ = usernameOf
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/oauth/github?code=x&state=y", nil)
		store := cookie.NewStore([]byte("oauth-identity-lock-secret"))
		sessions.Sessions("session", store)(c)
		// 与密码登录签发会话的字段集保持一致；SessionEpoch 按 0 比对。
		session := sessions.Default(c)
		session.Set("id", sessionUserID)
		session.Set("username", usernameOf(sessionUserID))
		session.Set("role", common.RoleCommonUser)
		session.Set("status", common.UserStatusEnabled)
		session.Set("group", "default")
		session.Set(constant.SessionKeyIDEpoch, int64(0))
		require.NoError(t, session.Save())
		return c
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, sessionUserID := range []int{9801, 9802} {
		ctx := newCtx(sessionUserID)
		wg.Add(1)
		go func(index int, userID int) {
			defer wg.Done()
			oauthUser := &oauth.OAuthUser{ProviderUserID: identity}
			<-start
			errs[index] = bindOAuthIdentityToCurrentUser(ctx, provider, oauthUser)
		}(i, sessionUserID)
	}
	close(start)
	wg.Wait()

	var bound []model.User
	require.NoError(t, model.DB.Where("github_id = ?", identity).Find(&bound).Error)
	require.Len(t, bound, 1,
		"同一 GitHub 身份不得同时挂进两个账户；失败一侧必须报错")

	losers := 0
	for _, err := range errs {
		if err != nil {
			losers++
		}
	}
	require.Equal(t, 1, losers, "第二个并发绑定必须显式失败，不能双双静默成功")
}

func TestOAuthIdentityLockKeysCoversBuiltInProviders(t *testing.T) {
	cases := []struct {
		provider oauth.Provider
		expect   string
	}{
		{&oauth.GitHubProvider{}, "oauth:identity:github:1"},
		{&oauth.DiscordProvider{}, "oauth:identity:discord:1"},
		{&oauth.OIDCProvider{}, "oauth:identity:oidc:1"},
		{&oauth.LinuxDOProvider{}, "oauth:identity:linuxdo:1"},
	}
	for _, tc := range cases {
		keys := oauthIdentityLockKeys(tc.provider, " 1 ")
		require.Equal(t, []string{tc.expect}, keys)
	}
	//空身份不建锁键，避免把「未登录」请求串行化到一个空账号桶。
	require.Nil(t, oauthIdentityLockKeys(&oauth.GitHubProvider{}, "   "))
	//custom 提供商由 user_oauth_bindings 唯一索引兜底，不叠加应用层锁。
	custom := &customOAuthTestBindingProvider{}
	require.Nil(t, oauthIdentityLockKeys(custom, "1"))
}

// customOAuthTestBindingProvider 是 CustomBindingProvider 形态的最小替身：
// GetProviderId 非零即视为 custom命名空间，身份唯一性由绑定表索引兜底。
type customOAuthTestBindingProvider struct {
	desktopOAuthTestProvider
}

func (p *customOAuthTestBindingProvider) GetProviderId() int { return 7 }

func usernameOf(id int) string {
	switch id {
	case 9801:
		return "gh-bind-a"
	case 9802:
		return "gh-bind-b"
	}
	return ""
}
