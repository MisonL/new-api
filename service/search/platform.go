// 平台搜索（10 个平台）。移植来源：dsh-union-search v0.10.x, MIT,
// https://github.com/drscrewdriver/dsh-union-search（请求与解析语义取自该插件
// src/engines/free/platform.ts；符号文案按本仓 ASCII 约定改写：星数写
// stars、 answered 状态不使用勾号）。
//
// 与 dsh 的差异：
//   - 不移植按平台的代理出口表（dsh 的 wikipedia/v2ex/reddit 走代理是其部署
//     环境约束，网关平台请求一律直连，可达性由管理员评估）；
//   - vimeo 空结果的回落走网关自己的回退链编排（SearchWithChain），
//     dsh 是在插件工具层调用默认 provider。
//
// 安全：平台请求 ctx 显式 WithFetchSSRFValidation(false)——目标 host 是固定
// 公网 API，逐跳 SSRF 校验生效且不读全局开关；响应上限 JSON API 1MB、HTML
// 整页 4MB（见 maxPlatformResponseBytes）；每平台 15s。
package search

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// platformTimeout 是每个平台请求的统一超时（方案 §3.9.8）。
const platformTimeout = 15 * time.Second

// maxPlatformResponseBytes 是平台抓取响应体的硬上限（4MB）。平台页面是整页
// HTML（YouTube 桌面结果页实测 1.2-1.9MB），搜索后端与抓取共用的 1MB 上限
// （maxResponseBytes）挡不住真实页面；超出仍由 common.ReadAllWithLimit 报错，
// 不静默截断。
const maxPlatformResponseBytes int64 = 4 << 20

// platformMaxResults / platformDefaultResults 是结果上限与默认值。
const (
	platformMaxResults    = 10
	platformDefaultResult = 5
)

// 平台基址是变量：单测指向 httptest。
var (
	platformGithubAPI   = "https://api.github.com"
	platformV2exBase    = "https://www.v2ex.com"
	platformBilibiliAPI = "https://api.bilibili.com"
	platformRedditBase  = "https://old.reddit.com"
	platformHnAPI       = "https://hn.algolia.com"
	platformStackAPI    = "https://api.stackexchange.com"
	platformNpmRegistry = "https://registry.npmjs.com"

	platformYoutubeURL = "https://www.youtube.com/results"
	platformVimeoURL   = "https://vimeo.com/search"
)

// wikipediaBaseByLang 按 dsh 语义：lang 为 en 走英文站，其余一律中文站。
// 变量便于单测指向 httptest。
var wikipediaBaseByLang = map[string]string{
	"en": "https://en.wikipedia.org",
	"zh": "https://zh.wikipedia.org",
}

func wikipediaBase(lang string) string {
	if lang == "en" {
		return wikipediaBaseByLang["en"]
	}
	return wikipediaBaseByLang["zh"]
}

// platformNoteV2ex 与 platformNoteNoResults 是结果级局限说明（dsh 同款语义，
// 文案保留英文：这些 note 是面向 Agent 的英文工作流提示）。
//
// 回落 note 按「上游直接拒绝」与「上游返回空结果」分开：两者的排障方向相反
// （前者是出口被封/上游改版，后者是查询本身没匹配），说错会把上游封锁误读成
// 查询无内容。
const (
	platformNoteV2ex      = "v2ex filters the hot-topics feed locally - not a site-wide search"
	platformNoteNoResults = "no results - try another engine set or a broader query"
	platformNoteVimeoFB   = "vimeo search page was empty - used a site:vimeo.com web search instead"
	platformNoteVimeoUp   = "vimeo upstream search was unavailable - used a site:vimeo.com web search instead"
	platformNoteRedditFB  = "reddit search api returned no results - used a site:reddit.com web search instead"
	platformNoteRedditUp  = "reddit search api was unavailable - used a site:reddit.com web search instead"
)

// platformSiteFallbackHost 是可用 site: 网页搜索回落的平台与其站点域名。
// 这两个平台的匿名上游端点已对网关出口不可用（reddit 的 search.json 返回
// 403 Blocked，vimeo 的搜索页返回 403 CAPTCHA Challenge）：dsh 的原实现只把
// 「抓不到结果」当回落条件，上游改为直接拒绝后这两个平台恒定失败。回落走网关
// 自己的回退链（provider 配的引擎），只保留该站点 host 的结果。
var platformSiteFallbackHost = map[string]string{
	"reddit": "reddit.com",
	"vimeo":  "vimeo.com",
}

// platformSiteFallbackLanguage 是回落查询使用的语言。平台的匿名上游请求本身
// 带 en-US Accept-Language（§3.9.8），回落必须用同一语言：英文站点在中文
// 部署下按 zh 检索会 0 结果（searxng 实测 site:vimeo.com + zh-CN 返回 0 条，
// 同一查询 + en 返回 20 条）。
var platformSiteFallbackLanguage = map[string]string{
	"reddit": "en",
	"vimeo":  "en",
}

// platformSiteFallback 用网关回退链做 site: 限定的网页搜索并只保留该平台 host
// 的结果。上游不可用（403/404 等）时用它兜底；回落本身失败时返回错误，不伪造
// 空结果。
func platformSiteFallback(ctx context.Context, platform, query string, opt Options) ([]Result, error) {
	host, ok := platformSiteFallbackHost[platform]
	if !ok {
		return nil, fmt.Errorf("search: platform %q has no site fallback", platform)
	}
	fallbackOpt := opt
	fallbackOpt.Language = platformSiteFallbackLanguage[platform]
	fallback, _, err := SearchWithChain(ctx, "site:"+host+" "+query, fallbackOpt, ChainRequest{})
	if err != nil {
		return nil, err
	}
	filtered := make([]Result, 0, len(fallback.Results))
	for _, item := range fallback.Results {
		parsed, err := url.Parse(item.URL)
		if err != nil {
			continue
		}
		itemHost := strings.ToLower(parsed.Hostname())
		if itemHost == host || strings.HasSuffix(itemHost, "."+host) {
			filtered = append(filtered, item)
		}
	}
	return filtered, nil
}

// IsKnownPlatform 报告平台 id 是否在 10 个平台清单内（配置校验与 handler 400 用）。
func IsKnownPlatform(id string) bool {
	return operation_setting.IsKnownPlatform(strings.ToLower(strings.TrimSpace(id)))
}

// SearchPlatform 是平台搜索入口（通道 D /v1/search/platform 的内核）。
// platforms 白名单校验由 handler 负责（未列入返回 400）；这里处理平台实现、
// 统一超时，以及 reddit/vimeo 上游不可用或空结果时的 site: 回落。
func SearchPlatform(ctx context.Context, platform string, query string, opt Options) (Response, error) {
	platform = strings.ToLower(strings.TrimSpace(platform))
	if !IsKnownPlatform(platform) {
		return Response{}, fmt.Errorf("search: unknown platform %q", platform)
	}
	maxResults := opt.MaxResults
	if maxResults <= 0 {
		maxResults = platformDefaultResult
	}
	if maxResults > platformMaxResults {
		maxResults = platformMaxResults
	}
	opt.MaxResults = maxResults

	attemptCtx, cancel := context.WithTimeout(ctx, platformTimeout)
	defer cancel()

	var results []Result
	var err error
	vimeoNote := ""
	redditNote := ""
	switch platform {
	case "github":
		results, err = searchGithub(attemptCtx, query, opt)
	case "v2ex":
		results, err = searchV2ex(attemptCtx, query, opt)
	case "bilibili":
		results, err = searchBilibili(attemptCtx, query, opt)
	case "reddit":
		results, redditNote, err = searchRedditWithFallback(attemptCtx, query, opt)
	case "hn":
		results, err = searchHackerNews(attemptCtx, query, opt)
	case "stackoverflow":
		results, err = searchStackOverflow(attemptCtx, query, opt)
	case "wikipedia":
		results, err = searchWikipedia(attemptCtx, query, opt)
	case "npm":
		results, err = searchNpm(attemptCtx, query, opt)
	case "youtube":
		results, err = searchYoutube(attemptCtx, query, opt)
	case "vimeo":
		results, vimeoNote, err = searchVimeoWithFallback(attemptCtx, query, opt)
	default:
		return Response{}, fmt.Errorf("search: unknown platform %q", platform)
	}
	if err != nil {
		return Response{}, err
	}

	response := Response{Provider: platform, Results: dedupeResults(results, maxResults)}
	notes := make([]string, 0, 3)
	switch platform {
	case "v2ex":
		notes = append(notes, platformNoteV2ex)
	case "reddit":
		if redditNote != "" {
			notes = append(notes, redditNote)
		}
	case "vimeo":
		if vimeoNote != "" {
			notes = append(notes, vimeoNote)
		}
	}
	if len(response.Results) == 0 {
		notes = append(notes, platformNoteNoResults)
	}
	response.Note = strings.Join(notes, "; ")
	return response, nil
}

// platformSSRFContext 固定平台请求的 SSRF 标记：调用方已显式标记时尊重原值
// （测试用 httptest 回环地址需 allowPrivate），未标记时显式禁止私网——目标
// host 是固定公网 API，逐跳校验生效且不读全局开关。
func platformSSRFContext(ctx context.Context) context.Context {
	if _, marked := common.FetchSSRFAllowPrivate(ctx); marked {
		return ctx
	}
	return common.WithFetchSSRFValidation(ctx, false)
}

// platformGet 发送平台 GET 请求：fetch 端点客户端（5 跳逐跳 SSRF）、显式
// 禁止私网、1MB 上限（JSON API 响应体足够小）。4xx/5xx 与传输错误归 transient
// （上游错误统一 502）。
func platformGet(ctx context.Context, id, target string, headers map[string]string) (backendResponse, error) {
	return platformGetLimited(ctx, id, target, headers, maxResponseBytes)
}

// platformGetLimited 是 platformGet 的带上限版本：上限由调用方按响应形态决定。
func platformGetLimited(ctx context.Context, id, target string, headers map[string]string, limit int64) (backendResponse, error) {
	req, err := http.NewRequestWithContext(platformSSRFContext(ctx), http.MethodGet, target, nil)
	if err != nil {
		return backendResponse{}, newProviderError(id, ClassUnknown, 0, sanitizeMessage(target, err.Error()))
	}
	req.Header.Set("User-Agent", defaultSearchUserAgent)
	req.Header.Set("Accept", "application/json")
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
	body, readErr := common.ReadAllWithLimit(resp.Body, limit)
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

// platformGetHTML 与 platformGet 相同，仅 Accept 与 Accept-Language 默认值
// 面向 HTML 抓取（dsh fetchVideoHtml 语义）。HTML 整页比 JSON API 大得多
// （YouTube 桌面结果页实测 1.2-1.9MB），因此用平台自己的 4MB 上限。
func platformGetHTML(ctx context.Context, id, target string, headers map[string]string) (backendResponse, error) {
	if headers == nil {
		headers = map[string]string{}
	}
	if _, ok := headers["Accept"]; !ok {
		headers["Accept"] = "text/html,application/xhtml+xml,application/json;q=0.9,*/*;q=0.8"
	}
	return platformGetLimited(ctx, id, target, headers, maxPlatformResponseBytes)
}

func searchGithub(ctx context.Context, query string, opt Options) ([]Result, error) {
	const id = "github"
	target := platformGithubAPI + "/search/repositories?q=" + url.QueryEscape(query) +
		"&per_page=" + strconv.Itoa(opt.MaxResults)
	resp, err := platformGet(ctx, id, target, map[string]string{"Accept": "application/vnd.github+json"})
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Items []struct {
			HTMLURL         string `json:"html_url"`
			FullName        string `json:"full_name"`
			Name            string `json:"name"`
			Description     string `json:"description"`
			StargazersCount int    `json:"stargazers_count"`
		} `json:"items"`
	}
	if err := common.Unmarshal(resp.Body, &parsed); err != nil {
		return nil, newProviderError(id, ClassInvalidResponse, resp.Status, sanitizeMessage(target, err.Error()))
	}
	results := make([]Result, 0, len(parsed.Items))
	for _, item := range parsed.Items {
		title := item.FullName
		if title == "" {
			title = item.Name
		}
		snippet := strings.TrimSpace(item.Description)
		if item.StargazersCount > 0 {
			if snippet != "" {
				snippet += " "
			}
			snippet += fmt.Sprintf("stars: %d", item.StargazersCount)
		}
		results = append(results, sanitizeResultTexts(Result{Title: title, URL: item.HTMLURL, Snippet: snippet}))
	}
	return results, nil
}

func searchV2ex(ctx context.Context, query string, opt Options) ([]Result, error) {
	const id = "v2ex"
	target := platformV2exBase + "/api/topics/hot.json"
	resp, err := platformGet(ctx, id, target, nil)
	if err != nil {
		return nil, err
	}
	var topics []struct {
		ID      int    `json:"id"`
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	if err := common.Unmarshal(resp.Body, &topics); err != nil {
		return nil, newProviderError(id, ClassInvalidResponse, resp.Status, sanitizeMessage(target, err.Error()))
	}
	needle := strings.ToLower(strings.TrimSpace(query))
	results := make([]Result, 0, opt.MaxResults)
	for _, topic := range topics {
		if !strings.Contains(strings.ToLower(topic.Title), needle) &&
			!strings.Contains(strings.ToLower(topic.Content), needle) {
			continue
		}
		item := Result{
			Title: topic.Title,
			URL:   fmt.Sprintf("%s/t/%d", platformV2exBase, topic.ID),
		}
		if topic.Content != "" {
			item.Snippet = truncateRunes(topic.Content, 200)
		}
		results = append(results, sanitizeResultTexts(item))
		if len(results) >= opt.MaxResults {
			break
		}
	}
	return results, nil
}

func searchBilibili(ctx context.Context, query string, opt Options) ([]Result, error) {
	const id = "bilibili"
	target := platformBilibiliAPI + "/x/web-interface/search/all/v2?keyword=" + url.QueryEscape(query)
	resp, err := platformGet(ctx, id, target, map[string]string{"Referer": "https://www.bilibili.com"})
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Result []struct {
				Data []struct {
					ArcURL string `json:"arcurl"`
					Title  string `json:"title"`
					BVID   string `json:"bvid"`
					Desc   string `json:"desc"`
				} `json:"data"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := common.Unmarshal(resp.Body, &parsed); err != nil {
		return nil, newProviderError(id, ClassInvalidResponse, resp.Status, sanitizeMessage(target, err.Error()))
	}
	if parsed.Code != 0 {
		return nil, newProviderError(id, ClassInvalidResponse, resp.Status,
			fmt.Sprintf("bilibili API error: %.200s", parsed.Message))
	}
	results := make([]Result, 0, opt.MaxResults)
	for _, section := range parsed.Data.Result {
		for _, item := range section.Data {
			if item.ArcURL == "" {
				continue
			}
			title := stripHTMLTags(item.Title)
			if title == "" {
				title = item.BVID
			}
			entry := Result{Title: title, URL: item.ArcURL}
			if item.Desc != "" {
				entry.Snippet = truncateRunes(item.Desc, 200)
			}
			results = append(results, sanitizeResultTexts(entry))
			if len(results) >= opt.MaxResults {
				return results, nil
			}
		}
	}
	return results, nil
}

func searchReddit(ctx context.Context, query string, opt Options) ([]Result, error) {
	const id = "reddit"
	target := platformRedditBase + "/search.json?q=" + url.QueryEscape(query) +
		"&limit=" + strconv.Itoa(opt.MaxResults) + "&sort=relevance"
	resp, err := platformGet(ctx, id, target, map[string]string{
		// UA 保留来源说明（Reddit API 条款要求可识别的客户端标识）。
		"User-Agent": defaultSearchUserAgent + " (new-api; github.com/QuantumNous/new-api)",
	})
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Data struct {
			Children []struct {
				Data struct {
					URL      string `json:"url"`
					Title    string `json:"title"`
					Selftext string `json:"selftext"`
				} `json:"data"`
			} `json:"children"`
		} `json:"data"`
	}
	if err := common.Unmarshal(resp.Body, &parsed); err != nil {
		return nil, newProviderError(id, ClassInvalidResponse, resp.Status, sanitizeMessage(target, err.Error()))
	}
	results := make([]Result, 0, len(parsed.Data.Children))
	for _, child := range parsed.Data.Children {
		if child.Data.URL == "" {
			continue
		}
		entry := Result{Title: child.Data.Title, URL: child.Data.URL}
		if child.Data.Selftext != "" {
			entry.Snippet = truncateRunes(child.Data.Selftext, 200)
		}
		results = append(results, sanitizeResultTexts(entry))
	}
	return results, nil
}

// searchRedditWithFallback 是 reddit 平台入口：上游匿名 JSON 端点不可用或
// 返回空结果时回落 site:reddit.com 网页搜索（回落走网关自己的回退链，见
// platformSiteFallback）。回落本身失败时返回上游错误，不伪造空结果。
func searchRedditWithFallback(ctx context.Context, query string, opt Options) ([]Result, string, error) {
	results, err := searchReddit(ctx, query, opt)
	if err == nil && len(results) > 0 {
		return results, "", nil
	}
	fallback, fallbackErr := platformSiteFallback(ctx, "reddit", query, opt)
	if fallbackErr != nil {
		if err != nil {
			return nil, "", err
		}
		return nil, "", fallbackErr
	}
	if len(fallback) == 0 {
		if err != nil {
			return nil, "", err
		}
		// 同 vimeo：回落结果被 host 过滤为空时仍记回落 note。
		return results, platformNoteRedditFB, nil
	}
	note := platformNoteRedditFB
	if err != nil {
		note = platformNoteRedditUp
	}
	return fallback, note, nil
}

func searchHackerNews(ctx context.Context, query string, opt Options) ([]Result, error) {
	const id = "hn"
	target := platformHnAPI + "/api/v1/search?query=" + url.QueryEscape(query) +
		"&hitsPerPage=" + strconv.Itoa(opt.MaxResults)
	resp, err := platformGet(ctx, id, target, nil)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Hits []struct {
			ObjectID    string  `json:"objectID"`
			URL         *string `json:"url"`
			Title       string  `json:"title"`
			StoryTitle  *string `json:"story_title"`
			Points      *int    `json:"points"`
			NumComments *int    `json:"num_comments"`
		} `json:"hits"`
	}
	if err := common.Unmarshal(resp.Body, &parsed); err != nil {
		return nil, newProviderError(id, ClassInvalidResponse, resp.Status, sanitizeMessage(target, err.Error()))
	}
	results := make([]Result, 0, len(parsed.Hits))
	for _, hit := range parsed.Hits {
		title := hit.Title
		if title == "" && hit.StoryTitle != nil {
			title = *hit.StoryTitle
		}
		if title == "" {
			continue
		}
		// 有外链用外链，纯讨论帖用 HN 讨论页。
		link := ""
		if hit.URL != nil {
			link = *hit.URL
		}
		if link == "" {
			link = "https://news.ycombinator.com/item?id=" + hit.ObjectID
		}
		entry := Result{Title: title, URL: link}
		if hit.Points != nil || hit.NumComments != nil {
			points, comments := 0, 0
			if hit.Points != nil {
				points = *hit.Points
			}
			if hit.NumComments != nil {
				comments = *hit.NumComments
			}
			entry.Snippet = fmt.Sprintf("HN discussion · %d points · %d comments", points, comments)
		}
		results = append(results, sanitizeResultTexts(entry))
	}
	return results, nil
}

func searchStackOverflow(ctx context.Context, query string, opt Options) ([]Result, error) {
	const id = "stackoverflow"
	target := platformStackAPI + "/2.3/search/advanced?order=desc&sort=relevance&q=" + url.QueryEscape(query) +
		"&site=stackoverflow&pagesize=" + strconv.Itoa(opt.MaxResults) + "&filter=!nNPvSNVZJS"
	resp, err := platformGet(ctx, id, target, nil)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Items []struct {
			Link        string `json:"link"`
			Title       string `json:"title"`
			Score       *int   `json:"score"`
			AnswerCount *int   `json:"answer_count"`
			IsAnswered  bool   `json:"is_answered"`
		} `json:"items"`
		ErrorMessage *string `json:"error_message"`
	}
	if err := common.Unmarshal(resp.Body, &parsed); err != nil {
		return nil, newProviderError(id, ClassInvalidResponse, resp.Status, sanitizeMessage(target, err.Error()))
	}
	if parsed.ErrorMessage != nil && *parsed.ErrorMessage != "" {
		return nil, newProviderError(id, ClassInvalidResponse, resp.Status, fmt.Sprintf("%.200s", *parsed.ErrorMessage))
	}
	results := make([]Result, 0, len(parsed.Items))
	for _, item := range parsed.Items {
		entry := Result{Title: item.Title, URL: item.Link}
		if item.Score != nil || item.AnswerCount != nil {
			score, answers := 0, 0
			if item.Score != nil {
				score = *item.Score
			}
			if item.AnswerCount != nil {
				answers = *item.AnswerCount
			}
			state := "unanswered"
			if item.IsAnswered {
				state = "answered"
			}
			entry.Snippet = fmt.Sprintf("%s · score %d · %d answers", state, score, answers)
		}
		results = append(results, sanitizeResultTexts(entry))
	}
	return results, nil
}

func searchWikipedia(ctx context.Context, query string, opt Options) ([]Result, error) {
	const id = "wikipedia"
	base := wikipediaBase(opt.Language)
	target := base + "/w/api.php?action=query&list=search&srsearch=" + url.QueryEscape(query) +
		"&format=json&srlimit=" + strconv.Itoa(opt.MaxResults)
	resp, err := platformGet(ctx, id, target, nil)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Query struct {
			Search []struct {
				Title   string `json:"title"`
				Snippet string `json:"snippet"`
			} `json:"search"`
		} `json:"query"`
	}
	if err := common.Unmarshal(resp.Body, &parsed); err != nil {
		return nil, newProviderError(id, ClassInvalidResponse, resp.Status, sanitizeMessage(target, err.Error()))
	}
	results := make([]Result, 0, len(parsed.Query.Search))
	for _, entry := range parsed.Query.Search {
		// snippet 含 <span class="searchmatch"> 高亮标签，剥掉。
		link := base + "/wiki/" + url.PathEscape(strings.ReplaceAll(entry.Title, " ", "_"))
		item := Result{Title: entry.Title, URL: link}
		if entry.Snippet != "" {
			item.Snippet = truncateRunes(stripHTMLTags(entry.Snippet), 200)
		}
		results = append(results, sanitizeResultTexts(item))
	}
	return results, nil
}

func searchNpm(ctx context.Context, query string, opt Options) ([]Result, error) {
	const id = "npm"
	target := platformNpmRegistry + "/-/v1/search?text=" + url.QueryEscape(query) +
		"&size=" + strconv.Itoa(opt.MaxResults)
	resp, err := platformGet(ctx, id, target, nil)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Objects []struct {
			Package struct {
				Name        string `json:"name"`
				Version     string `json:"version"`
				Description string `json:"description"`
				Links       struct {
					NPM string `json:"npm"`
				} `json:"links"`
			} `json:"package"`
		} `json:"objects"`
	}
	if err := common.Unmarshal(resp.Body, &parsed); err != nil {
		return nil, newProviderError(id, ClassInvalidResponse, resp.Status, sanitizeMessage(target, err.Error()))
	}
	results := make([]Result, 0, len(parsed.Objects))
	for _, object := range parsed.Objects {
		pkg := object.Package
		if pkg.Name == "" {
			continue
		}
		link := pkg.Links.NPM
		if link == "" {
			link = "https://www.npmjs.com/package/" + pkg.Name
		}
		entry := Result{Title: pkg.Name, URL: link}
		if pkg.Version != "" || pkg.Description != "" {
			version := pkg.Version
			if version == "" {
				version = "?"
			}
			snippet := "v" + version
			if pkg.Description != "" {
				snippet += " — " + truncateRunes(pkg.Description, 160)
			}
			entry.Snippet = snippet
		}
		results = append(results, sanitizeResultTexts(entry))
	}
	return results, nil
}

// ---------------------------------------------------------------------------
// YouTube（ytInitialData 平衡花括号解析）与 Vimeo（搜索页正则）
// ---------------------------------------------------------------------------

// sliceBalancedObject 从 text[start] 的 '{' 起做花括号配对，返回完整 JSON
// 子串（跳过字符串内的括号；JSON 结构字符均为 ASCII 单字节，按字节扫描安全）。
func sliceBalancedObject(text string, start int) string {
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(text); i++ {
		ch := text[i]
		if inString {
			switch {
			case escaped:
				escaped = false
			case ch == '\\':
				escaped = true
			case ch == '"':
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return text[start : i+1]
			}
		}
	}
	return ""
}

// collectByKey 递归收集对象图里所有 key === searchKey 的值。
func collectByKey(node any, searchKey string, out *[]map[string]any) {
	switch value := node.(type) {
	case []any:
		for _, item := range value {
			collectByKey(item, searchKey, out)
		}
	case map[string]any:
		for key, child := range value {
			if key == searchKey {
				if m, ok := child.(map[string]any); ok {
					*out = append(*out, m)
				}
			}
			collectByKey(child, searchKey, out)
		}
	}
}

// jsonFieldString 取 map 内字符串字段（缺键或类型不符返回空串）。
func jsonFieldString(node map[string]any, key string) string {
	if node == nil {
		return ""
	}
	if value, ok := node[key].(string); ok {
		return value
	}
	return ""
}

// jsonRunsText 取 {runs:[{text:...}]} 或 {simpleText:...} 形态的首个文本。
func jsonRunsText(node map[string]any, key string) string {
	if node == nil {
		return ""
	}
	field, ok := node[key].(map[string]any)
	if !ok {
		return ""
	}
	if text := jsonFieldString(field, "simpleText"); text != "" {
		return text
	}
	runs, ok := field["runs"].([]any)
	if !ok || len(runs) == 0 {
		return ""
	}
	first, ok := runs[0].(map[string]any)
	if !ok {
		return ""
	}
	return jsonFieldString(first, "text")
}

func searchYoutube(ctx context.Context, query string, opt Options) ([]Result, error) {
	const id = "youtube"
	target := platformYoutubeURL + "?search_query=" + url.QueryEscape(query)
	resp, err := platformGetHTML(ctx, id, target, map[string]string{"Accept-Language": "en-US,en;q=0.9"})
	if err != nil {
		return nil, err
	}
	body := string(resp.Body)
	idx := strings.Index(body, "ytInitialData")
	if idx < 0 {
		return nil, newProviderError(id, ClassInvalidResponse, resp.Status, "YouTube: ytInitialData not found")
	}
	brace := strings.Index(body[idx:], "{")
	if brace < 0 {
		return nil, newProviderError(id, ClassInvalidResponse, resp.Status, "YouTube: could not parse ytInitialData")
	}
	jsonText := sliceBalancedObject(body, idx+brace)
	if jsonText == "" {
		return nil, newProviderError(id, ClassInvalidResponse, resp.Status, "YouTube: could not parse ytInitialData")
	}
	var data map[string]any
	if err := common.UnmarshalJsonStr(jsonText, &data); err != nil {
		return nil, newProviderError(id, ClassInvalidResponse, resp.Status, "YouTube: invalid ytInitialData JSON")
	}
	var renderers []map[string]any
	collectByKey(data, "videoRenderer", &renderers)

	results := make([]Result, 0, opt.MaxResults)
	for _, vr := range renderers {
		videoID := jsonFieldString(vr, "videoId")
		if videoID == "" {
			continue
		}
		title := jsonRunsText(vr, "title")
		owner := jsonRunsText(vr, "ownerText")
		if owner == "" {
			owner = jsonRunsText(vr, "longBylineText")
		}
		bits := []string{}
		if owner != "" {
			bits = append(bits, owner)
		}
		if v := jsonRunsText(vr, "lengthText"); v != "" {
			bits = append(bits, v)
		}
		if v := jsonRunsText(vr, "viewCountText"); v != "" {
			bits = append(bits, v)
		}
		if v := jsonRunsText(vr, "publishedTimeText"); v != "" {
			bits = append(bits, v)
		}
		entry := Result{URL: "https://www.youtube.com/watch?v=" + videoID}
		if title != "" {
			entry.Title = stripHTMLTags(title)
		}
		if len(bits) > 0 {
			entry.Snippet = strings.Join(bits, " · ")
		}
		results = append(results, sanitizeResultTexts(entry))
		if len(results) >= opt.MaxResults {
			break
		}
	}
	return results, nil
}

var (
	vimeoVideoURIRe = regexp.MustCompile(`"uri"\s*:\s*"/videos/(\d+)"`)
	vimeoNameRe     = regexp.MustCompile(`"name"\s*:\s*"((?:[^"\\]|\\.)*)"`)
)

func searchVimeo(ctx context.Context, query string, opt Options) ([]Result, error) {
	const id = "vimeo"
	target := platformVimeoURL + "?q=" + url.QueryEscape(query)
	resp, err := platformGetHTML(ctx, id, target, map[string]string{"Accept-Language": "en-US,en;q=0.9"})
	if err != nil {
		return nil, err
	}
	body := string(resp.Body)
	results := make([]Result, 0, opt.MaxResults)
	seen := map[string]bool{}
	for _, match := range vimeoVideoURIRe.FindAllStringSubmatchIndex(body, -1) {
		videoID := body[match[2]:match[3]]
		if seen[videoID] {
			continue
		}
		seen[videoID] = true
		entry := Result{URL: "https://vimeo.com/" + videoID}
		windowStart := match[0] - 600
		if windowStart < 0 {
			windowStart = 0
		}
		windowEnd := match[1] + 200
		if windowEnd > len(body) {
			windowEnd = len(body)
		}
		if nameMatch := vimeoNameRe.FindStringSubmatch(body[windowStart:windowEnd]); nameMatch != nil {
			// JSON 字符串字面量解码；失败用原文（dsh 语义）。
			var title string
			if err := common.UnmarshalJsonStr(`"`+nameMatch[1]+`"`, &title); err == nil && title != "" {
				entry.Title = stripHTMLTags(title)
			} else {
				entry.Title = stripHTMLTags(nameMatch[1])
			}
		}
		results = append(results, sanitizeResultTexts(entry))
		if len(results) >= opt.MaxResults {
			break
		}
	}
	return results, nil
}

// searchVimeoWithFallback 是 vimeo 平台入口：搜索页为空或上游直接拒绝
// （vimeo 现在对匿名请求返回 403 CAPTCHA Challenge）时回落 site:vimeo.com
// 网页搜索（回落走网关自己的回退链，见 platformSiteFallback）。回落本身失败
// 时返回上游错误，不伪造空结果。
func searchVimeoWithFallback(ctx context.Context, query string, opt Options) ([]Result, string, error) {
	results, err := searchVimeo(ctx, query, opt)
	if err == nil && len(results) > 0 {
		return results, "", nil
	}
	fallback, fallbackErr := platformSiteFallback(ctx, "vimeo", query, opt)
	if fallbackErr != nil {
		if err != nil {
			return nil, "", err
		}
		return nil, "", fallbackErr
	}
	if len(fallback) == 0 {
		if err != nil {
			return nil, "", err
		}
		// 回落链成功但结果被 host 过滤为空：仍记回落 note，排障时能看出走过
		// site: 搜索，而不是只剩通用 no results。
		return results, platformNoteVimeoFB, nil
	}
	note := platformNoteVimeoFB
	if err != nil {
		note = platformNoteVimeoUp
	}
	return fallback, note, nil
}
