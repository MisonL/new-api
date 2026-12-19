// 搜索/抓取手册（移植 dsh-union-search v0.11.0, MIT,
// https://github.com/drscrewdriver/dsh-union-search 的 search_fetch_tool_manual
// 与 HELP_TOPICS；identity/troubleshooting 中的插件配置名已改写为本仓的
// search_setting 字段）。手册文本是唯一真相：docs/operations/search-backend.md
// 从这些常量校对，不另立第二份。
package search

import (
	"fmt"
	"strings"
)

// manualHelpTopics 是静态主题（与 dsh HELP_TOPICS 对应，配置名按本仓改写）。
var manualHelpTopics = map[string]string{
	"fetch-types":     `advance_fetch dispatches on the response body, not on the file extension: HTML/XML -> GitHub-Flavored Markdown (invisible nodes dropped, GFM tables with colspan caps, portal-page cleanup); mode="text" -> plain text without markdown syntax; JSON bodies pass through as text; RSS/Atom XML (root rss or feed) passes through as text; any other content-type passes through as text with the type named in the note. Encoding is resolved Content-Type charset -> BOM -> <meta charset> within the first 2KB -> utf-8 fallback, with gb2312/gbk mapped to gb18030, so legacy Chinese sites do not come back mojibake. Relative links are absolutized against the final URL after redirects and tracking params (utm_*, gclid, fbclid, mc_eid, igshid) are stripped. Frameset pages note that frame contents are not fetched. maxChars caps the extraction (default 20000, hard max 60000) and cuts at line boundaries.`,
	"fields-syntax":   `fields="label=selector;label=selector|attribute" - semicolon-separated, one entry per label. Each entry is resolved with a CSS selector against the raw server-served HTML, first match wins; with |attribute it reads that attribute, otherwise the collapsed inner text. Values are whitespace-collapsed and capped at 500 characters. When fields is set the result is [{label,value}] instead of markdown, and a label that matches nothing yields an empty value rather than an error, so a batch of probes keeps reporting. selector alone narrows the converted scope and joins multiple matches with a horizontal rule; a selector matching 0 nodes falls back to whole-page output and says so in the note. Fields are resolved against the whole document, not the selector scope. Neither form sees a JS-rendered DOM: a target that only exists after client-side hydration cannot be matched.`,
	"identity":        `Fetch identity is a settings concern, not a per-call argument: fetch_user_agent (override the default browser UA), fetch_referer, and fetch_cookie_map_env (name of an environment variable whose value holds the cookie table, one line per domain: "domain cookie-string", # starts a comment line). A cookie line is attached only when the fetch target matches that domain (subdomains included) and is sent over https only; it is never forwarded across a cross-domain redirect, so a 302 to another host drops the credential. Keep cookies in the environment variable instead of pasting them into chat. fetch_allow_private additionally admits loopback/private/link-local/metadata addresses; the protocol gate (http/https only) and the 5-hop redirect cap are enforced either way.`,
	"troubleshooting": `Failure shapes you can rely on: an anti-bot challenge page served with HTTP 200 (captcha or verification wording on a body under 1500 characters) is reported as an error rather than returned as content. A login-walled or client-rendered page returns only the server shell plus a note saying the content needs rendering - fetch never executes scripts, so anything built by client-side hydration is simply absent. A selector that matched 0 nodes falls back to whole-page output with a note, so probe once without a selector when unsure. Endpoints disabled by the gateway configuration are reported explicitly instead of being skipped silently. Non-2xx responses are reported with the HTTP status and final host, and more than 5 redirect hops abort.`,
	"time-filters":    `advanced_search timeRange accepts fixed tiers (day, week, month, year), a relative span such as 12h, 3d, 2w, 2mo or 1y, or an absolute date YYYY-MM-DD meaning published after that date. Engines that only expose fixed tiers (Tavily, SearXNG, DuckDuckGo) get your window mapped to the nearest one: up to 2 days -> day, up to 14 -> week, up to 90 -> month, otherwise year; engines with exact support honour the real count. A value that does not parse is ignored rather than rejected, so the search still runs unfiltered - check the note in the result when freshness matters.`,
}

// manualToolTopics 是工具名到主题组合的映射（dsh TOOL_TOPICS）。
var manualToolTopics = map[string][]string{
	"advance_fetch":   {"fetch-types", "fields-syntax", "identity", "troubleshooting"},
	"advanced_search": {"time-filters", "engines"},
}

// ManualStaticTopicIDs 返回静态主题 id（list 枚举用）。
func ManualStaticTopicIDs() []string {
	return []string{"fetch-types", "fields-syntax", "identity", "troubleshooting", "time-filters"}
}

// IsManualToolTopic 报告 topic 是否为工具名组合主题。
func IsManualToolTopic(topic string) bool {
	_, ok := manualToolTopics[strings.ToLower(strings.TrimSpace(topic))]
	return ok
}

// ManualStaticText 返回静态主题文本；未知主题返回错误（controller 转 404）。
func ManualStaticText(topic string) (string, error) {
	text, ok := manualHelpTopics[strings.ToLower(strings.TrimSpace(topic))]
	if !ok {
		return "", fmt.Errorf("unknown manual topic %q", topic)
	}
	return text, nil
}

// ManualListText 枚举工具名与主题（topic=list 或空）。
func ManualListText() string {
	tools := make([]string, 0, len(manualToolTopics))
	for tool := range manualToolTopics {
		tools = append(tools, tool)
	}
	return "Query by tool name: " + strings.Join(tools, ", ") + ".\nOr by topic: " +
		strings.Join(ManualStaticTopicIDs(), ", ") + "."
}

// ManualToolText 返回工具名对应的主题组合文本（engines 主题由管理端动态提供，
// 公开端点对 engines 一律 404，见 controller）。
func ManualToolText(topic string) (string, error) {
	topics, ok := manualToolTopics[strings.ToLower(strings.TrimSpace(topic))]
	if !ok {
		return "", fmt.Errorf("unknown manual topic %q", topic)
	}
	var sections []string
	for _, key := range topics {
		text := ""
		if help, ok := manualHelpTopics[key]; ok {
			text = help
		} else {
			text = "engines: only available on the admin manual endpoint (GET /api/option/search/manual?topic=engines)."
		}
		sections = append(sections, "["+key+"]\n"+text)
	}
	return strings.Join(sections, "\n\n"), nil
}

// ManualEnginesText 是管理端动态 engines 主题（方案 §3.9.10）：已启用后端、
// 显式专用后端、auto/multi 模式、免 key 后端、全部可用 id。隐藏项只报数量。
func ManualEnginesText(settings EnabledEnginesView) string {
	var builder strings.Builder
	builder.WriteString("Currently enabled: " + joinOrNone(settings.Enabled) + ".")
	if len(settings.ExplicitOnly) > 0 {
		builder.WriteString(" Billable model-based, explicit selection only: " + strings.Join(settings.ExplicitOnly, ", ") + ".")
	}
	builder.WriteString(" Modes: multi (parallel merge), auto (language/time routing).")
	if len(settings.Free) > 0 {
		builder.WriteString(" Free keyless: " + strings.Join(settings.Free, ", ") + ".")
	}
	builder.WriteString(" Enabled ids (pass as engine): " + joinOrNone(settings.Usable) + ".")
	if settings.HiddenUnusableCount > 0 {
		builder.WriteString(fmt.Sprintf(" %d more engine(s) are enabled but unusable until their API key or prerequisite is configured - ask before naming one.", settings.HiddenUnusableCount))
	}
	return builder.String()
}

func joinOrNone(ids []string) string {
	if len(ids) == 0 {
		return "none"
	}
	return strings.Join(ids, ", ")
}

// EnabledEnginesView 是管理端 engines 主题的输入视图（controller 从配置推导）。
type EnabledEnginesView struct {
	Enabled             []string // 已启用且可用的非显式专用后端
	ExplicitOnly        []string // 已启用的模型内置后端
	Free                []string // 免 key 且可用的后端（FreeProviderIDs 交集）
	Usable              []string // 全部可用 id（Enabled + ExplicitOnly）
	HiddenUnusableCount int      // 已启用但缺 key/前置不可用的数量（不列 id）
}
