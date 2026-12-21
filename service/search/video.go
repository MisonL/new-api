// 视频搜索（Bing Videos / DDG Videos）。移植来源：dsh-union-search v0.10.x,
// MIT, https://github.com/drscrewdriver/dsh-union-search（vrhm 解析、vqd token
// 与合并语义取自该插件 src/engines/free/video.ts 与 video_search 工具层）。
//
// 语义（方案 §3.9.8）：source 缺省依次 bing→ddg，合并到上限即停；URL 去重；
// 缺源记 note；全空报错（不返回空成功）；每源 15s。
package search

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
)

const videoSourceTimeout = 15 * time.Second

// videoBingFormCode 是 Bing 视频搜索表单的表单码（Bing 首页
// <form action="/videos/search"> 的隐藏域 form=QBLH）。带上它 Bing 服务端
// 才渲染完整卡片列表，缺失时只返回 1 张卡片，其余依赖 JS 懒加载。
const videoBingFormCode = "QBLH"

var (
	videoBingURL       = "https://www.bing.com/videos/search"
	videoDdgLandingURL = "https://duckduckgo.com"
	videoDdgJSURL      = "https://duckduckgo.com/v.js"

	videoBingVRHMRe  = regexp.MustCompile(`vrhm="([^"]*)"`)
	videoDdgVQDRe    = regexp.MustCompile(`vqd=["']?([\d-]+)`)
	videoBingCaptcha = regexp.MustCompile(`(?i)captcha|unusual traffic|robot check`)
)

// videoSourceOrder 按 dsh video_search：显式 bing/ddg 单源，否则双源合并。
func videoSourceOrder(source string) ([]string, error) {
	normalized := strings.ToLower(strings.TrimSpace(source))
	switch normalized {
	case "":
		return []string{"bing", "ddg"}, nil
	case "bing", "ddg":
		return []string{normalized}, nil
	default:
		return nil, fmt.Errorf("search: unknown video source %q", source)
	}
}

// SearchVideos 是视频搜索入口（通道 D /v1/search/video 的内核）。
// enable_video_search 门控由 handler 负责（关闭返回 404）；全部源为空时返回
// 错误，handler 统一 502。
func SearchVideos(ctx context.Context, query string, source string, opt Options) (Response, error) {
	order, err := videoSourceOrder(source)
	if err != nil {
		return Response{}, err
	}
	maxResults := opt.MaxResults
	if maxResults <= 0 {
		maxResults = platformDefaultResult
	}
	if maxResults > platformMaxResults {
		maxResults = platformMaxResults
	}
	opt.MaxResults = maxResults

	collected := make([]Result, 0, maxResults)
	used := make([]string, 0, len(order))
	var firstError error
	for _, videoSource := range order {
		attemptCtx, cancel := context.WithTimeout(ctx, videoSourceTimeout)
		results, sourceErr := searchOneVideoSource(attemptCtx, videoSource, query, opt)
		cancel()
		if sourceErr != nil {
			if firstError == nil {
				firstError = sourceErr
			}
			continue
		}
		if len(results) > 0 {
			used = append(used, videoSource)
		}
		collected = append(collected, results...)
		if len(collected) >= maxResults {
			break
		}
	}

	deduped := dedupeResults(collected, maxResults)
	if len(deduped) == 0 {
		if firstError != nil {
			return Response{}, fmt.Errorf("search: video search failed: %w", firstError)
		}
		return Response{}, fmt.Errorf("search: video search failed: no results")
	}

	response := Response{Provider: strings.Join(used, "+"), Results: deduped}
	missed := make([]string, 0, len(order))
	for _, videoSource := range order {
		missedFlag := true
		for _, hit := range used {
			if hit == videoSource {
				missedFlag = false
				break
			}
		}
		if missedFlag {
			missed = append(missed, videoSource)
		}
	}
	if len(missed) > 0 && len(used) > 0 {
		response.Note = strings.Join(missed, ",") + " returned nothing"
	}
	return response, nil
}

func searchOneVideoSource(ctx context.Context, source, query string, opt Options) ([]Result, error) {
	if source == "bing" {
		return searchBingVideos(ctx, query, opt)
	}
	return searchDdgVideos(ctx, query, opt)
}

// videoGet 与 platformGet 相同：fetch 客户端逐跳 SSRF（未标记时显式禁私网）、
// 1MB 上限、显式超时由调用方 ctx 控制。
func videoGet(ctx context.Context, id, target string, headers map[string]string) (backendResponse, error) {
	req, err := http.NewRequestWithContext(platformSSRFContext(ctx), http.MethodGet, target, nil)
	if err != nil {
		return backendResponse{}, newProviderError(id, ClassUnknown, 0, sanitizeMessage(target, err.Error()))
	}
	req.Header.Set("User-Agent", defaultSearchUserAgent)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/json;q=0.9,*/*;q=0.8")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	client, err := service.NewFetchEndpointHTTPClient()
	if err != nil {
		return backendResponse{}, newProviderError(id, ClassTransient, 0, sanitizeMessage(target, err.Error()))
	}
	resp, err := client.Do(req)
	if err != nil {
		return backendResponse{}, newProviderError(id, ClassTransient, 0, sanitizeMessage(target, err.Error()))
	}
	defer resp.Body.Close()
	body, readErr := common.ReadAllWithLimit(resp.Body, maxResponseBytes)
	if readErr != nil {
		return backendResponse{}, newProviderError(id, ClassInvalidResponse, resp.StatusCode,
			sanitizeMessage(target, readErr.Error()))
	}
	if resp.StatusCode >= 400 {
		return backendResponse{}, newProviderError(id, ClassTransient, resp.StatusCode,
			fmt.Sprintf("upstream returned status %d", resp.StatusCode))
	}
	return backendResponse{Status: resp.StatusCode, Header: resp.Header, Body: body, FinalURL: target}, nil
}

// marketForLanguage 是语言到 Bing market 的映射（dsh LANG_PROFILES；默认 zh-CN）。
func marketForLanguage(lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "en":
		return "en-US"
	case "ru":
		return "ru-RU"
	case "ja":
		return "ja-JP"
	case "de":
		return "de-DE"
	case "fr":
		return "fr-FR"
	case "es":
		return "es-ES"
	case "ko":
		return "ko-KR"
	default:
		return "zh-CN"
	}
}

func searchBingVideos(ctx context.Context, query string, opt Options) ([]Result, error) {
	const id = "bing_videos"
	params := url.Values{}
	params.Set("q", query)
	count := opt.MaxResults
	if count < 1 {
		count = 1
	}
	params.Set("count", strconv.Itoa(count))
	// Bing 服务端只对自己视频搜索表单提交的请求渲染完整卡片列表：缺少该
	// 表单码时（表单隐藏域 form=QBLH，见 www.bing.com?scope=video 的
	// <form action="/videos/search">）zh-CN 市场首页仅带 1 张 vrhm 卡片，
	// 其余靠 JS 懒加载，纯 HTTP 抓取拿不到。
	params.Set("FORM", videoBingFormCode)
	if market := marketForLanguage(opt.Language); market != "" {
		params.Set("mkt", market)
	}
	resp, err := videoGet(ctx, id, videoBingURL+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	body := string(resp.Body)
	head := body
	if len(head) > 5000 {
		head = head[:5000]
	}
	if videoBingCaptcha.MatchString(head) {
		return nil, newProviderError(id, ClassBotWall, resp.Status,
			"Bing Videos is rate-limited right now (anti-bot challenge, usually temporary)")
	}

	// 结果卡片里 <div class="vrhdata" vrhm="{...json...}">：murl 播放地址、
	// vt 标题、du 来源站点、vd 时长（与 SearXNG bing_videos 同款）。
	results := make([]Result, 0, opt.MaxResults)
	for _, match := range videoBingVRHMRe.FindAllStringSubmatch(body, -1) {
		var meta struct {
			MURL string `json:"murl"`
			VT   string `json:"vt"`
			DU   string `json:"du"`
			VD   string `json:"vd"`
		}
		decoded := html.UnescapeString(match[1])
		if err := common.UnmarshalJsonStr(decoded, &meta); err != nil {
			continue
		}
		if meta.MURL == "" {
			continue
		}
		entry := Result{URL: meta.MURL}
		if meta.VT != "" {
			entry.Title = stripHTMLTags(meta.VT)
		}
		var metaBits []string
		for _, bit := range []string{meta.DU, meta.VD} {
			if strings.TrimSpace(bit) != "" {
				metaBits = append(metaBits, bit)
			}
		}
		if len(metaBits) > 0 {
			entry.Snippet = strings.Join(metaBits, " · ")
		}
		results = append(results, sanitizeResultTexts(entry))
	}
	return dedupeResults(results, opt.MaxResults), nil
}

func searchDdgVideos(ctx context.Context, query string, opt Options) ([]Result, error) {
	const id = "ddg_videos"
	landing, err := videoGet(ctx, id,
		videoDdgLandingURL+"/?q="+url.QueryEscape(query)+"&iax=videos&ia=videos", nil)
	if err != nil {
		return nil, err
	}
	vqdMatch := videoDdgVQDRe.FindStringSubmatch(string(landing.Body))
	if vqdMatch == nil {
		return nil, newProviderError(id, ClassInvalidResponse, landing.Status,
			"DuckDuckGo Videos: could not obtain vqd token")
	}

	params := url.Values{}
	params.Set("l", "us-en")
	params.Set("o", "json")
	params.Set("q", query)
	params.Set("vqd", vqdMatch[1])
	params.Set("f", ",,,")
	params.Set("p", "1")
	resp, err := videoGet(ctx, id, videoDdgJSURL+"?"+params.Encode(),
		map[string]string{"Accept": "application/json, text/javascript, */*"})
	if err != nil {
		return nil, err
	}
	text := string(resp.Body)
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return nil, newProviderError(id, ClassInvalidResponse, resp.Status,
			"DuckDuckGo Videos: unexpected response")
	}
	var parsed struct {
		Results []struct {
			Title     string `json:"title"`
			URL       string `json:"url"`
			Content   string `json:"content"`
			Duration  string `json:"duration"`
			Uploader  string `json:"uploader"`
			Published string `json:"published"`
		} `json:"results"`
	}
	if err := common.UnmarshalJsonStr(text[start:end+1], &parsed); err != nil {
		return nil, newProviderError(id, ClassInvalidResponse, resp.Status,
			"DuckDuckGo Videos: invalid JSON")
	}

	results := make([]Result, 0, len(parsed.Results))
	for _, item := range parsed.Results {
		videoURL := ddgVideoURL(item.URL, item.Content)
		if videoURL == "" {
			continue
		}
		// content 只作 url 缺失时的地址回退（见 ddgVideoURL）；snippet 由
		// uploader/duration/published 拼接（与 dsh 一致）。
		var bits []string
		for _, bit := range []string{item.Uploader, item.Duration, item.Published} {
			if strings.TrimSpace(bit) != "" {
				bits = append(bits, bit)
			}
		}
		entry := Result{URL: videoURL}
		if item.Title != "" {
			entry.Title = stripHTMLTags(item.Title)
		}
		if len(bits) > 0 {
			entry.Snippet = strings.Join(bits, " · ")
		}
		results = append(results, sanitizeResultTexts(entry))
	}
	return dedupeResults(results, opt.MaxResults), nil
}

// ddgVideoURL 选 DDG 视频条目地址：优先 url 字段（旧形态），缺失时回退
// content——线上 v.js 的 results[] 已不带 url，页面地址放在 content（绝对
// http/https 地址）；content 是普通说明文字时必须跳过，不能当 URL 用。
// content 里混进说明文字或空白时整条丢弃：整串当 URL 会产出非法链接，
// 截断取首 token 又可能指向另一个地址，都不如不返回。
func ddgVideoURL(itemURL, content string) string {
	if trimmed := strings.TrimSpace(itemURL); trimmed != "" {
		return trimmed
	}
	trimmed := strings.TrimSpace(content)
	if strings.ContainsAny(trimmed, " \t\r\n") {
		return ""
	}
	if !strings.HasPrefix(trimmed, "http://") && !strings.HasPrefix(trimmed, "https://") {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return ""
	}
	return trimmed
}
