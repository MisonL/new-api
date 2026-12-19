package search

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

func TestBuildProviderRejectsUnknown(t *testing.T) {
	_, err := BuildProvider(ProviderConfig{Name: "nope"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "未知后端")

	_, err = BuildProvider(ProviderConfig{Name: ""})
	require.Error(t, err)
}

func TestBuildProviderRejectsCredentialEnvThatIsNotEnvName(t *testing.T) {
	_, err := BuildProvider(ProviderConfig{Name: "exa", CredentialEnv: "sk-abcdef"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "环境变量名")
}

func TestRegisterProviderPanicsOnUnknownId(t *testing.T) {
	require.Panics(t, func() { RegisterProvider("not_a_provider", func(ProviderConfig) (Provider, error) { return nil, nil }) })
}

func TestKnownAndRegisteredProviderIDs(t *testing.T) {
	require.Len(t, KnownProviderIDs(), 29)
	require.Contains(t, RegisteredProviderIDs(), "searxng")
	require.Contains(t, RegisteredProviderIDs(), "bing")
	require.True(t, IsProviderImplemented("searxng"))
	require.True(t, IsProviderImplemented("serpbase"))
	require.True(t, IsProviderImplemented("openai"))
	// 29 个已知后端在阶段 5 后全部注册。
	for _, id := range KnownProviderIDs() {
		require.True(t, IsProviderImplemented(id), "后端 %s 应已注册", id)
	}
	require.True(t, IsExplicitOnlyProvider("openai"))
	require.False(t, IsExplicitOnlyProvider("bing"))
}

func TestCredentialResolution(t *testing.T) {
	t.Setenv("MOONSHOT_API_KEY", "moon-key")
	require.Equal(t, "moon-key", lookupCredential("kimi", ProviderConfig{Name: "kimi"}))
	require.Equal(t, "MOONSHOT_API_KEY", CredentialEnvName("kimi", ProviderConfig{Name: "kimi"}))

	// 显式 credential_env 优先
	t.Setenv("CUSTOM_KIMI_KEY", "custom-key")
	require.Equal(t, "custom-key", lookupCredential("kimi", ProviderConfig{Name: "kimi", CredentialEnv: "CUSTOM_KIMI_KEY"}))
	require.Equal(t, "CUSTOM_KIMI_KEY", CredentialEnvName("kimi", ProviderConfig{Name: "kimi", CredentialEnv: "CUSTOM_KIMI_KEY"}))

	// 回退名：doubao 用 WEB_SEARCH_API_KEY，gemini 用 GOOGLE_API_KEY
	t.Setenv("WEB_SEARCH_API_KEY", "web-key")
	require.Equal(t, "web-key", lookupCredential("doubao", ProviderConfig{Name: "doubao"}))
	t.Setenv("GOOGLE_API_KEY", "google-key")
	require.Equal(t, "google-key", lookupCredential("gemini", ProviderConfig{Name: "gemini"}))

	// 无 key 返回空串
	require.Empty(t, lookupCredential("kimi", ProviderConfig{Name: "kimi", CredentialEnv: "MISSING_KEY_ENV"}))
}

func TestRequiresCredential(t *testing.T) {
	require.False(t, requiresCredential("searxng"))
	require.False(t, requiresCredential("bing"))
	require.False(t, requiresCredential("anysearch"))
	require.False(t, requiresCredential("tinyfish"))
	require.True(t, requiresCredential("kimi"))
	require.True(t, requiresCredential("perplexity"))
	require.True(t, requiresCredential("openai"))
}

func TestDoBackendRequestRejectsRedirect(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/landing", http.StatusFound)
	}))
	defer redirector.Close()

	req, err := http.NewRequest(http.MethodGet, redirector.URL+"/start", nil)
	require.NoError(t, err)
	_, err = doBackendRequest(context.Background(), "bing", req)
	require.Error(t, err)
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassTransient, failure.Class)
	require.Equal(t, http.StatusFound, failure.Status)
	require.NotContains(t, failure.Message, target.URL, "错误文案不得包含重定向目标")
}

func TestDoBackendRequestEnforcesBodyLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("a", int(maxResponseBytes)+1024)))
	}))
	defer server.Close()

	req, err := http.NewRequest(http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	_, err = doBackendRequest(context.Background(), "bing", req)
	require.Error(t, err, "超限必须报错而不是截断")
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassInvalidResponse, failure.Class)
}

func TestDoBackendRequestClassifiesStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	req, err := http.NewRequest(http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	_, err = doBackendRequest(context.Background(), "tavily", req)
	require.Error(t, err)
	var failure *ProviderError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, ClassTransient, failure.Class)
	require.True(t, failure.RateLimited)
	require.Equal(t, 30, int(failure.RetryAfter.Seconds()))
}

func TestSanitizeMessageStripsEndpointAndSecrets(t *testing.T) {
	message := sanitizeMessage("http://admin:secret@127.0.0.1:8888/search", "failed at http://admin:secret@127.0.0.1:8888/search key sk-abcdefgh")
	require.NotContains(t, message, "secret")
	require.NotContains(t, message, "sk-abcdefgh")
	require.LessOrEqual(t, len([]rune(message)), messageLimit+3)
}

func TestEffectiveFallbackOnDistinguishesNilAndEmpty(t *testing.T) {
	require.Len(t, operation_setting.EffectiveFallbackOn(nil), 6)
	require.Empty(t, operation_setting.EffectiveFallbackOn([]string{}))
}

func TestProviderConfigFromCarriesPerplexityParams(t *testing.T) {
	cfg := providerConfigFrom("perplexity", operation_setting.SearchProviderSetting{
		SearchType:           " fast ",
		Country:              " us ",
		SearchLanguageFilter: []string{" EN ", "zh"},
	}, 5, "zh")
	require.Equal(t, "fast", cfg.SearchType)
	require.Equal(t, "US", cfg.Country)
	require.Equal(t, []string{"en", "zh"}, cfg.SearchLanguageFilter)
}
