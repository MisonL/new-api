package search

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestMissingCredentialEnvUsesProviderSetting(t *testing.T) {
	captureSearchSettings(t)
	t.Setenv("MOONSHOT_API_KEY", "")
	t.Setenv("CUSTOM_KIMI_ENV", "configured-key")
	applySearchSetting(t, map[string]string{"providers": `{"kimi":{"credential_env":"CUSTOM_KIMI_ENV"}}`})
	require.Empty(t, MissingCredentialEnv("kimi"))
	t.Setenv("CUSTOM_KIMI_ENV", "")
	t.Setenv("MOONSHOT_API_KEY", "canonical-key")
	require.Equal(t, "CUSTOM_KIMI_ENV", MissingCredentialEnv("kimi"))
}

func TestBackendBodyErrorsDoNotExposeUpstreamText(t *testing.T) {
	const canary = "UPSTREAM_PRIVATE_CANARY"
	cases := []struct {
		id   string
		base *string
		body string
	}{
		{"perplexity", &perplexitySearchBaseURL, `{"error":{"message":"UPSTREAM_PRIVATE_CANARY"}}`},
		{"serpbase", &serpbaseBaseURL, `{"status":1001,"error":"UPSTREAM_PRIVATE_CANARY"}`},
		{"baidu", &baiduSearchBaseURL, `{"code":10001,"message":"UPSTREAM_PRIVATE_CANARY"}`},
		{"zhipu", &zhipuSearchBaseURL, `{"error":{"code":"UPSTREAM_PRIVATE_CANARY","message":"UPSTREAM_PRIVATE_CANARY"}}`},
		{"bocha", &bochaSearchBaseURL, `{"code":1,"message":"UPSTREAM_PRIVATE_CANARY"}`},
		{"metaso", &metasoSearchBaseURL, `{"code":1,"msg":"UPSTREAM_PRIVATE_CANARY"}`},
		{"doubao", &doubaoSearchBaseURL, `{"ResponseMetadata":{"Error":{"Code":"UPSTREAM_PRIVATE_CANARY","Message":"UPSTREAM_PRIVATE_CANARY"}}}`},
		{"openai", &openaiDefaultBaseURL, `{"error":{"message":"UPSTREAM_PRIVATE_CANARY"}}`},
		{"gemini", &geminiDefaultBaseURL, `{"error":{"message":"UPSTREAM_PRIVATE_CANARY"}}`},
		{"claude", &claudeDefaultBaseURL, `{"error":{"message":"UPSTREAM_PRIVATE_CANARY"}}`},
		{"grok", &grokDefaultBaseURL, `{"error":{"message":"UPSTREAM_PRIVATE_CANARY"}}`},
		{"anysearch", &anysearchBaseURL, `{"code":42,"message":"UPSTREAM_PRIVATE_CANARY"}`},
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			t.Setenv("PHASE_FIVE_TEST_KEY", "configured-key")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(server.Close)
			swapBaseURL(t, tc.base, server.URL)
			provider, err := BuildProvider(ProviderConfig{Name: tc.id, CredentialEnv: "PHASE_FIVE_TEST_KEY"})
			require.NoError(t, err)
			_, err = provider.Search(context.Background(), "q", Options{MaxResults: 1})
			var failure *ProviderError
			require.ErrorAs(t, err, &failure)
			require.NotContains(t, failure.Message, canary)
			result := engineTestFailure(EngineTestResult{Engine: tc.id}, err)
			raw, marshalErr := common.Marshal(result)
			require.NoError(t, marshalErr)
			require.NotContains(t, string(raw), canary)
		})
	}
}

func TestMCPBodyErrorsDoNotExposeUpstreamText(t *testing.T) {
	const canary = "UPSTREAM_PRIVATE_CANARY"
	cases := []struct {
		id   string
		base *string
	}{
		{"tinyfish", &tinyfishMCPBaseURL},
		{"aliyun", &aliyunMCPBaseURL},
		{"zhihu_global", &zhihuMCPBaseURL},
		{"exa", &exaMCPBaseURL},
		{"keenable", &keenableMCPBaseURL},
		{"parallel", &parallelMCPBaseURL},
	}
	for _, tc := range cases {
		for _, body := range []string{
			`{"error":{"message":"UPSTREAM_PRIVATE_CANARY"}}`,
			`{"result":{"isError":true,"content":[{"type":"text","text":"UPSTREAM_PRIVATE_CANARY"}]}}`,
		} {
			t.Run(tc.id+body[:10], func(t *testing.T) {
				for _, name := range canonicalCredentialEnvs[tc.id] {
					t.Setenv(name, "")
				}
				cfg := ProviderConfig{Name: tc.id}
				if requiresCredential(tc.id) {
					t.Setenv("PHASE_FIVE_TEST_KEY", "configured-key")
					cfg.CredentialEnv = "PHASE_FIVE_TEST_KEY"
				}
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = w.Write([]byte(body))
				}))
				t.Cleanup(server.Close)
				swapBaseURL(t, tc.base, server.URL)
				provider, err := BuildProvider(cfg)
				require.NoError(t, err)
				_, err = provider.Search(context.Background(), "q", Options{MaxResults: 1})
				var failure *ProviderError
				require.ErrorAs(t, err, &failure)
				require.NotContains(t, failure.Message, canary)
			})
		}
	}
}

func TestSearchWithChainHourFilterIsApplied(t *testing.T) {
	captureSearchSettings(t)
	t.Setenv("PERPLEXITY_API_KEY", "configured-key")
	applySearchSetting(t, map[string]string{"provider": "bing", "provider_order": `["perplexity"]`})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload := decodeBody(t, r)
		require.Equal(t, "hour", payload["search_recency_filter"])
		_, _ = w.Write([]byte(`{"results":[{"url":"https://example.com/hour","title":"Hour"}]}`))
	}))
	t.Cleanup(server.Close)
	swapBaseURL(t, &perplexitySearchBaseURL, server.URL)
	filter, ok := parseTimeRange("hour")
	require.True(t, ok)
	require.Equal(t, time.Hour, filter.Duration)
	response, _, err := SearchWithChain(context.Background(), "q", Options{TimeRange: "hour"}, ChainRequest{})
	require.NoError(t, err)
	require.Equal(t, "perplexity", response.Provider)
	require.Contains(t, response.Note, "preferred skipped (time-filter)")
	require.NotContains(t, response.Note, "ignored (unparseable)")
}
