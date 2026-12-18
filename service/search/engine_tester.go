// 管理端引擎测试执行器（对应 dsh runEngineTest，方案 §3.9.10）。复用
// BuildProvider 与编排层的 attemptProvider（含 transient 一次重试）；不计费、
// 不写消费日志、不受 SearchEndpointRateLimit 限制（这些由 controller 保证）。
package search

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// 引擎测试预算：逐引擎 60s、整批 120s、最大并发 3（方案 §3.9.10）。
const (
	engineTestPerEngine  = 60 * time.Second
	engineTestBatchTotal = 120 * time.Second
	engineTestMaxConc    = 3
	engineTestMaxResults = 20
)

// engineTestRetryInterval 是 0 结果重试的间隔，变量便于测试注入。
var engineTestRetryInterval = 500 * time.Millisecond

// engineTestDefaultQuery 是缺省测试查询（probe 同款，dsh 语义：常见词保证
// 健康实例至少命中一条）。
const engineTestDefaultQuery = "hello world"

// EngineTestStatus 是单引擎测试状态。
type EngineTestStatus string

const (
	EngineTestOK       EngineTestStatus = "ok"
	EngineTestFail     EngineTestStatus = "fail"
	EngineTestDisabled EngineTestStatus = "disabled"
)

// EngineTestResult 是单引擎测试结果（对外 JSON 形态即管理端响应）。
type EngineTestResult struct {
	Engine       string   `json:"engine"`
	Status       string   `json:"status"`
	Results      []Result `json:"results,omitempty"`
	EngineUsed   string   `json:"engine_used,omitempty"`
	SampleTitle  string   `json:"sample_title,omitempty"`
	SampleURL    string   `json:"sample_url,omitempty"`
	Note         string   `json:"note,omitempty"`
	Error        string   `json:"error,omitempty"`
	FailureClass string   `json:"failure_class,omitempty"`
}

// EngineTestRequest 是管理端测试请求（POST /api/option/search/test）。
type EngineTestRequest struct {
	Engines    []string `json:"engines"`
	Query      string   `json:"query"`
	TimeRange  string   `json:"time_range"`
	MaxResults int      `json:"max_results"`
}

// EngineTestEnabledEngines 返回缺省测试集合：已启用（provider/provider_order/
// explicit_engine_allowlist 列出）且非显式专用的真实引擎，不含 auto/multi。
func EngineTestEnabledEngines(settings operation_setting.SearchSetting) []string {
	enabled := map[string]bool{}
	if normalized := normalizeProviderID(settings.Provider); normalized != "" {
		enabled[normalized] = true
	}
	for _, id := range settings.ProviderOrder {
		if normalized := normalizeProviderID(id); normalized != "" {
			enabled[normalized] = true
		}
	}
	for _, id := range settings.ExplicitEngineAllowlist {
		if normalized := normalizeProviderID(id); normalized != "" {
			enabled[normalized] = true
		}
	}
	ids := make([]string, 0, len(enabled))
	for id := range enabled {
		if id == "auto" || id == "multi" || IsExplicitOnlyProvider(id) {
			continue
		}
		ids = append(ids, id)
	}
	// 按 ChainProviderIDs 的固定顺序输出，保证结果顺序稳定。
	ordered := make([]string, 0, len(ids))
	for _, id := range operation_setting.ChainProviderIDs() {
		if enabled[id] {
			ordered = append(ordered, id)
		}
	}
	return ordered
}

// RunEngineTests 执行引擎测试：显式列出 engines 时按列出执行（模型内置与
// auto/multi 只有显式列出才测）；缺省为已启用非显式专用集合。逐引擎 60s、
// 整批 120s、并发 3；结果顺序与输入一致。
func RunEngineTests(ctx context.Context, req EngineTestRequest) []EngineTestResult {
	settings := operation_setting.GetSearchSetting()
	engines := req.Engines
	if len(engines) == 0 {
		engines = EngineTestEnabledEngines(settings)
	}
	query := strings.TrimSpace(req.Query)
	if query == "" {
		query = engineTestDefaultQuery
	}
	maxResults := req.MaxResults
	if maxResults <= 0 {
		maxResults = 2
	}
	if maxResults > engineTestMaxResults {
		maxResults = engineTestMaxResults
	}
	opt := Options{MaxResults: maxResults, Language: settings.Language, Recency: req.TimeRange}

	batchCtx, cancel := context.WithTimeout(ctx, engineTestBatchTotal)
	defer cancel()

	results := make([]EngineTestResult, len(engines))
	sem := make(chan struct{}, engineTestMaxConc)
	var wg sync.WaitGroup
	for i, engine := range engines {
		wg.Add(1)
		go func(index int, id string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			engineCtx, engineCancel := context.WithTimeout(batchCtx, engineTestPerEngine)
			defer engineCancel()
			results[index] = runEngineTest(engineCtx, settings, id, query, opt)
		}(i, engine)
	}
	wg.Wait()
	return results
}

// runEngineTest 执行单引擎：disabled 显式标注；auto/multi 走真实路由并报告
// 实际命中；普通引擎缺 key 返回 fail 并指出环境变量名；0 结果重试一次。
func runEngineTest(ctx context.Context, settings operation_setting.SearchSetting, id, query string, opt Options) EngineTestResult {
	normalized := normalizeProviderID(id)
	result := EngineTestResult{Engine: normalized}

	for _, disabled := range settings.DisabledProviders {
		if normalizeProviderID(disabled) == normalized {
			result.Status = string(EngineTestDisabled)
			result.Note = "disabled in disabled_providers"
			return result
		}
	}

	if normalized == "auto" || normalized == "multi" {
		// 真实路由：auto 按 CJK/时间选路，multi 走 provider_order 并发合并。
		req := ChainRequest{Engine: normalized}
		response, _, err := SearchWithChain(ctx, query, opt, req)
		if err != nil {
			return engineTestFailure(result, err)
		}
		result.Status = string(EngineTestOK)
		result.EngineUsed = response.Provider
		result.Results = response.Results
		fillSample(&result, response)
		result.Note = response.Note
		return result
	}

	entry := settings.Providers[normalized]
	cfg := providerConfigFrom(normalized, entry, opt.MaxResults, opt.Language)
	if requiresCredential(normalized) && lookupCredential(normalized, cfg) == "" {
		result.Status = string(EngineTestFail)
		result.Error = fmt.Sprintf("%s not configured", CredentialEnvName(normalized, cfg))
		return result
	}
	provider, buildErr := BuildProvider(cfg)
	if buildErr != nil {
		result.Status = string(EngineTestFail)
		result.Error = sanitizeMessage("", buildErr.Error())
		result.FailureClass = string(ClassUnknown)
		return result
	}

	response, failure := attemptProvider(ctx, settings, provider, normalized, query, opt)
	if failure != nil {
		result.Status = string(EngineTestFail)
		result.Error = failure.Detail()
		result.FailureClass = string(failure.Class)
		result.Note = failure.Message
		return result
	}
	if len(response.Results) == 0 {
		// 0 结果重试一次（dsh 语义），仍为空则按 invalid-response 判 fail。
		if engineTestRetryInterval > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(engineTestRetryInterval):
			}
		}
		response, failure = attemptProvider(ctx, settings, provider, normalized, query, opt)
		if failure != nil {
			result.Status = string(EngineTestFail)
			result.Error = failure.Detail()
			result.FailureClass = string(failure.Class)
			result.Note = failure.Message
			return result
		}
		if len(response.Results) == 0 {
			result.Status = string(EngineTestFail)
			result.Error = "returned 0 results"
			result.FailureClass = string(ClassInvalidResponse)
			return result
		}
	}
	result.Status = string(EngineTestOK)
	result.EngineUsed = response.Provider
	result.Results = response.Results
	fillSample(&result, response)
	result.Note = response.Note
	return result
}

func engineTestFailure(result EngineTestResult, err error) EngineTestResult {
	result.Status = string(EngineTestFail)
	failure := asProviderError(result.Engine, err)
	result.FailureClass = string(failure.Class)
	result.Error = failure.Detail()
	result.Note = failure.Message
	return result
}

// MissingCredentialEnv 返回需要密钥的后端缺失的环境变量名；已配置或免 key
// 返回空。管理端 engines 手册与引擎测试的缺 key 提示用它。
func MissingCredentialEnv(id string) string {
	normalized := normalizeProviderID(id)
	if !requiresCredential(normalized) {
		return ""
	}
	settings := operation_setting.GetSearchSetting()
	cfg := providerConfigFrom(normalized, settings.Providers[normalized], settings.MaxResults, settings.Language)
	if lookupCredential(normalized, cfg) == "" {
		return CredentialEnvName(normalized, cfg)
	}
	return ""
}

func fillSample(result *EngineTestResult, response Response) {
	if len(response.Results) == 0 {
		return
	}
	result.SampleTitle = response.Results[0].Title
	result.SampleURL = response.Results[0].URL
}
