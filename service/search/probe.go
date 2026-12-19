// SearXNG 实例探测（对应 dsh searxng-probe，方案 §3.9.10）。RootAuth 管理端
// 专用：探测目标来自管理员输入，示例即 127.0.0.1:8888 这类内网地址，因此
// 显式 allowPrivate；协议白名单与 userinfo 拒绝仍然强制。
package search

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
)

const (
	probeMaxURLs     = 20
	probeTimeout     = 5 * time.Second
	probeMaxConc     = 5
	probeTestQuery   = "hello world"
	probeResultLimit = 1 << 20
)

// ProbeResult 是单个实例的探测结果。
type ProbeResult struct {
	URL       string `json:"url"`
	OK        bool   `json:"ok"`
	LatencyMs int64  `json:"latency_ms"`
	Status    int    `json:"status,omitempty"`
	Results   int    `json:"results,omitempty"`
	Hint      string `json:"hint,omitempty"`
}

// ProbeInstances 逐 URL 探测 GET {base}/search?q=hello world&format=json。
// HTTP 200 且 JSON results 为数组即 ok（0 结果不判失败）；200 非 JSON 给
// settings.yml 放行 json 的提示。并发 5、单 URL 5s。候选地址不自动保存。
func ProbeInstances(ctx context.Context, rawURLs []string) ([]ProbeResult, error) {
	if len(rawURLs) > probeMaxURLs {
		return nil, fmt.Errorf("search: 探测 URL 最多 %d 个", probeMaxURLs)
	}
	bases := make([]string, 0, len(rawURLs))
	for _, raw := range rawURLs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		trimmed = strings.TrimRight(trimmed, "/")
		parsed, err := url.Parse(trimmed)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return nil, fmt.Errorf("search: 探测 URL 必须是合法 http/https 地址: %q", raw)
		}
		if parsed.User != nil {
			return nil, fmt.Errorf("search: 探测 URL 不允许携带 userinfo: %q", raw)
		}
		if parsed.Host == "" {
			return nil, fmt.Errorf("search: 探测 URL 缺少 host: %q", raw)
		}
		bases = append(bases, trimmed)
	}
	if len(bases) == 0 {
		return nil, fmt.Errorf("search: 没有可探测的 http/https 实例地址")
	}

	results := make([]ProbeResult, len(bases))
	sem := make(chan struct{}, probeMaxConc)
	var wg sync.WaitGroup
	for i, base := range bases {
		wg.Add(1)
		go func(index int, target string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[index] = probeOneInstance(ctx, target)
		}(i, base)
	}
	wg.Wait()
	return results, nil
}

func probeOneInstance(ctx context.Context, base string) ProbeResult {
	result := ProbeResult{URL: base}
	attemptCtx, cancel := context.WithTimeout(common.WithFetchSSRFValidation(ctx, true), probeTimeout)
	defer cancel()

	target := base + "/search?q=" + url.QueryEscape(probeTestQuery) + "&format=json"
	startedAt := time.Now()
	req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, target, nil)
	if err != nil {
		result.LatencyMs = time.Since(startedAt).Milliseconds()
		result.Hint = sanitizeMessage(target, err.Error())
		return result
	}
	req.Header.Set("User-Agent", defaultSearchUserAgent)
	req.Header.Set("Accept", "application/json")

	client, clientErr := service.NewFetchEndpointHTTPClient()
	if clientErr != nil {
		result.LatencyMs = time.Since(startedAt).Milliseconds()
		result.Hint = sanitizeMessage(target, clientErr.Error())
		return result
	}
	resp, doErr := client.Do(req)
	result.LatencyMs = time.Since(startedAt).Milliseconds()
	if doErr != nil {
		result.Hint = searxngProbeHint(base, 0, sanitizeMessage(target, doErr.Error()))
		return result
	}
	defer resp.Body.Close()
	result.Status = resp.StatusCode

	body, readErr := common.ReadAllWithLimit(resp.Body, probeResultLimit)
	if readErr != nil {
		result.Hint = sanitizeMessage(target, readErr.Error())
		return result
	}

	if resp.StatusCode != http.StatusOK {
		result.Hint = searxngProbeHint(base, resp.StatusCode, "")
		return result
	}
	var parsed struct {
		Results []json.RawMessage `json:"results"`
	}
	if jsonErr := common.Unmarshal(body, &parsed); jsonErr != nil || parsed.Results == nil {
		// 200 但拿不到 JSON results 数组：format 未放行或被反爬页拦截。
		result.Hint = searxngProbeHint(base, http.StatusForbidden, "") +
			" (response is not a JSON results array)"
		return result
	}
	result.OK = true
	result.Results = len(parsed.Results)
	return result
}

// searxngProbeHint 是探测失败的行动提示（dsh searxngFailureHint 语义）。
func searxngProbeHint(base string, status int, message string) string {
	host := ""
	if parsed, err := url.Parse(base); err == nil {
		host = strings.ToLower(parsed.Hostname())
	}
	isLocal := host == "localhost" || host == "127.0.0.1" || host == "::1" ||
		host == "[::1]" || host == "host.docker.internal"
	if status == http.StatusForbidden {
		return "SearXNG 需在 settings.yml 的 search.formats 中加入 json 才开放 JSON API, 改后重启实例"
	}
	if isLocal && (strings.Contains(message, "connection refused") || strings.Contains(message, "connect: connection refused") ||
		strings.Contains(message, "EOF") || strings.Contains(message, "no such host")) {
		return "本地实例不可达: 确认容器已启动且端口已映射, 默认 8080 - docker run -p 8080:8080 searxng/searxng"
	}
	return ""
}
