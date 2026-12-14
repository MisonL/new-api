package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type emailMergeStubProvider struct{}

func (p *emailMergeStubProvider) GetName() string                                { return "Stub" }
func (p *emailMergeStubProvider) IsEnabled() bool                                { return true }
func (p *emailMergeStubProvider) GetProviderPrefix() string                      { return "stub_" }
func (p *emailMergeStubProvider) IsUserIDTaken(string) bool                      { return false }
func (p *emailMergeStubProvider) FillUserByProviderID(*model.User, string) error { return nil }
func (p *emailMergeStubProvider) SetProviderUserID(*model.User, string)          {}
func (p *emailMergeStubProvider) ExchangeToken(context.Context, string, *gin.Context) (*oauth.OAuthToken, error) {
	return nil, nil
}
func (p *emailMergeStubProvider) GetUserInfo(context.Context, *oauth.OAuthToken) (*oauth.OAuthUser, error) {
	return nil, nil
}

func resolveEmailMergeInTest(t *testing.T, oauthUser *oauth.OAuthUser, allowMerge bool) (*oauthUserResolutionResult, error) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(sessions.Sessions("session", cookie.NewStore([]byte("email-merge-test-secret"))))
	var result *oauthUserResolutionResult
	var fnErr error
	router.GET("/txn", func(c *gin.Context) {
		result, fnErr = findOrCreateOAuthUserWithOptions(c, &emailMergeStubProvider{}, oauthUser, sessions.Default(c), oauthFindOrCreateOptions{
			AllowAutoRegister:     true,
			AllowAutoMergeByEmail: allowMerge,
			InitialRole:           common.RoleCommonUser,
		})
	})
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/txn", nil)
	router.ServeHTTP(recorder, req)
	return result, fnErr
}

// 按邮箱自动合并账户只能发生在 IdP 明确断言邮箱已验证时：IdP 说 false 时
// 合并等于任何能在 IdP 侧填进受害者邮箱的人都能接管本地账户。
func TestAutoMergeByEmailRejectsExplicitlyUnverifiedEmail(t *testing.T) {
	setupCustomOAuthJWTControllerTestDB(t)
	victim := &model.User{
		Id:       6101,
		Username: "merge-victim",
		Email:    "victim@example.com",
		Password: "hashed",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
	}
	require.NoError(t, model.DB.Create(victim).Error)

	unverified := false
	result, err := resolveEmailMergeInTest(t, &oauth.OAuthUser{
		ProviderUserID: "external-1",
		Username:       "attacker",
		Email:          "victim@example.com",
		EmailVerified:  &unverified,
	}, true)
	require.NoError(t, err)
	require.False(t, result.EmailMergeTriggered, "email_verified=false 不得触发按邮箱合并")
	require.NotEqual(t, victim.Id, result.User.Id, "不得登录进受害者账户")
}

// 对照：IdP 明确断言已验证时合并仍然生效，这个保护不能把功能整个关掉。
func TestAutoMergeByEmailStillWorksForVerifiedEmail(t *testing.T) {
	setupCustomOAuthJWTControllerTestDB(t)
	victim := &model.User{
		Id:       6102,
		Username: "merge-verified",
		Email:    "verified@example.com",
		Password: "hashed",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
	}
	require.NoError(t, model.DB.Create(victim).Error)

	verified := true
	result, err := resolveEmailMergeInTest(t, &oauth.OAuthUser{
		ProviderUserID: "external-2",
		Username:       "owner",
		Email:          "verified@example.com",
		EmailVerified:  &verified,
	}, true)
	require.NoError(t, err)
	require.True(t, result.EmailMergeTriggered, "已验证邮箱的合并必须保留")
	require.Equal(t, victim.Id, result.User.Id)
}
