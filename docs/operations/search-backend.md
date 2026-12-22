# 内置搜索后端部署与配置

本文是网关自建搜索（AI 工具客户端的内置搜索）的运维说明：SearXNG 编排、29 个后端、环境变量、时间过滤、缓存与抓取、合规风险与来源许可。

设计依据：[ai-tools-search-support-plan-v2.md](../architecture/ai-tools-search-support-plan-v2.md)（v2.4）。手册文本以 `service/search/manual.go` 的常量为唯一真相，本文与之保持同一口径。

## 1. 总开关与最小启用

搜索能力默认关闭。最小可用配置：

1. 启动 SearXNG（见下一节），拿到 `http://127.0.0.1:8888`。
2. 在「系统设置 → 模型 → 搜索后端」开启 `enabled`，`provider` 保持 `searxng`。
3. 在 `providers.searxng` 写入 `{"searxng_mode":"local","endpoint":"http://127.0.0.1:8888"}`。

此时只有 SearXNG 一个后端会被调用；其余 28 个后端必须显式加入 `provider_order`（或请求 `engine` 的白名单 `explicit_engine_allowlist`）才生效。未列出的后端零请求。

关键默认值（`search_setting.*`）：

| 键 | 默认 | 说明 |
| --- | --- | --- |
| `enabled` | false | 总开关；关闭时通道 A/D 与边车全部不生效 |
| `provider` | searxng | 首选后端；`auto`/`multi` 为虚拟模式 |
| `timeout_ms` | 30000 | 单后端超时上限（500-60000） |
| `total_timeout_ms` | 30000 | 回退链总预算（1000-120000） |
| `max_results` | 8 | 结果条数上限（1-20） |
| `language` | zh | 语言档案（zh/en/ru/ja/de/fr/es/ko） |
| `cache_enabled` / `cache_ttl_minutes` | false / 5 | 跨请求缓存，默认关闭（0-5 分钟） |
| `multi_max_engines` | 3 | multi 并发引擎数（1-10） |
| `fallback_on` | 六类全开 | 显式空数组 = 任何失败立即中止 |
| `platforms` | [] | 平台搜索全部禁用 |
| `billing_tool_name` | web_search | 搜索费的价格键（工具定价） |
| `unmatched_tool_policy` | reject | 未命中边车时的内置工具处理：reject/strip |

### 1.1 客户端形态

- **Claude Code（默认）**：`/v1/messages` 边车——单个 `web_search*` 工具、`tool_choice` 指向该工具、单条 user 消息以 `Perform a web search for the query:` 开头；三条全中由网关本地应答。
- **Claude Code（CCR）**：`/v1/code/sessions/{id}/worker/web-search|fetch` 显式端点。
- **dsh**：内置 web 搜索（`dsh-web-search-deepseek`）与边车同形，但**不发 `tool_choice`**（缺省 `tool_choice` + 同一条固定前缀即视为边车形态；缺省 `tool_choice` 而消息不匹配的请求仍按原样透传）。把它的 endpoint 指向本网关的 `/v1/messages`，即可复用同一批搜索后端，不消耗上游模型 token；模型名仍走网关渠道路由。
- **Codex / Kimi / 通用客户端**：分别走 `/v1/alpha/search`、`/coding/v1/search|fetch`、`/v1/search*`（通道 A/D）。

## 2. SearXNG 三态编排

`providers.searxng.searxng_mode` 三态严格互斥，任一态都不向其他态回落：

- `local`（默认，安全差异：dsh 默认 public）：只用 `endpoint`，本机 compose 为 `http://127.0.0.1:8888`。网关跑在容器里时 endpoint 必须换成容器可达地址（如 `http://host.docker.internal:8888` 或同一 compose 网络内的服务名）。
- `custom`：只用 `endpoints` 列表；为空视为配置错误，不偷用公网池。
- `public`：只用内置公网池（`https://opnxng.com`、`https://priv.au`、`https://searx.be`、`https://searx.tiekoetter.com`、`https://search.inetol.net`、`https://paulgo.io`）。属第三方 egress，必须显式选择。

`custom` 且实例数 >= 2 时，前两个实例并发双发，都成功则按 URL 去重合并（两实例都命中的条目置前）；一个成功用该结果；都失败再按顺序尝试剩余实例。`local`/`public` 按顺序故障转移。聚合失败原因只写应用日志（剥离端点），不进入客户端错误或消费日志。

仓库自带编排（独立容器、网络与卷，不共享其他环境）：

```bash
cp deploy/env/search-searxng.env.example deploy/env/search-searxng.env
# 编辑 SEARCH_SEARXNG_SECRET（openssl rand -base64 32），不要提交真实密钥
docker compose -f deploy/compose/search-searxng.yml --env-file deploy/env/search-searxng.env up -d
curl 'http://127.0.0.1:8888/search?q=test&format=json'
```

- 镜像按 digest 固定；只监听 `127.0.0.1:${SEARCH_SEARXNG_PORT:-8888}`。
- `deploy/compose/searxng/settings.yml` 已打开 `search.formats: [html, json]`；网关只请求 `format=json`。
- `SEARXNG_SECRET` 由环境变量注入，环境变量优先于 settings.yml 中的字面量。

SearXNG 语言：`searxng_language` 缺省 `auto` = 按查询文字检测（假名→ja、谚文→ko、西里尔→ru、汉字→zh-CN），检测不到按 `language`；显式值锁定。

## 3. 29 个后端

id 使用 snake_case。`providers.<id>.credential_env` 只存环境变量名，实际取值在调用时 `os.Getenv`；为空时用下表的规范名。密钥不写 DB、不进日志、不进错误文案、不出现在消费日志。

### 首批（10 个）

| id | 费用/鉴权 | 时间过滤 | 备注 |
| --- | --- | --- | --- |
| `searxng` | 自建，无 key | 支持 | 三态，见上一节 |
| `bing` | 免费，无 key；HTML 抓取 | 忽略 | 查询 token 相关性校验；可能触发反爬，默认不启用 |
| `ddg` | 免费，无 key；HTML 抓取 | 支持 | 202/anomaly 判 bot-wall |
| `ddg_lite` | 免费，无 key；HTML 抓取 | 支持 | |
| `anysearch` | 免 key 匿名额度，可选 Bearer（`ANYSEARCH_API_KEY`） | 无 | 带 key 401/403 时同引擎匿名重试一次并 sticky 忽略该 key（只存指纹） |
| `exa` | 免 key MCP，或 Bearer（`EXA_API_KEY`） | 精确 | 有 key 走 REST，无 key 走 MCP |
| `tavily` | 免 key（keyless 头），或 Bearer（`TAVILY_API_KEY`） | 固定档 | |
| `keenable` | 免 key MCP，或 `X-API-Key`（`KEENABLE_API_KEY`） | 精确 | |
| `firecrawl` | 免 key 匿名额度，或 Bearer（`FIRECRAWL_API_KEY`） | 固定档/绝对日期 | |
| `parallel` | 免 key MCP，或 `X-API-Key`（`PARALLEL_API_KEY`） | 有 key 精确；无 key 软过滤 | |

### 付费（15 个，含 tinyfish）

| id | 规范环境变量 | 时间过滤 |
| --- | --- | --- |
| `perplexity` | `PERPLEXITY_API_KEY` | `search_recency_filter`（含 hour） |
| `deepseek_official` | `DEEPSEEK_API_KEY` | 无 |
| `serpbase` | `SERPBASE_API_KEY` | 无 |
| `serply` | `SERPLY_API_KEY` | 无 |
| `you` | `YOUCOM_API_KEY` | 无 |
| `baidu` | `BAIDU_API_KEY` | `page_time`（精确区间） |
| `kimi` | `MOONSHOT_API_KEY` | 无 |
| `tinyfish` | `TINYFISH_API_KEY`（可空，匿名 MCP） | 暂不传 |
| `aliyun` | `DASHSCOPE_API_KEY` | 无 |
| `zhihu_global` | `ZHIHU_API_KEY` | `publish_time`（unix 秒） |
| `zhihu_site` | `ZHIHU_API_KEY` | 无 |
| `zhipu` | `ZHIPU_API_KEY` | `search_recency_filter` 固定档 |
| `bocha` | `BOCHA_API_KEY` | `freshness` 固定档 |
| `metaso` | `METASO_API_KEY` | 无 |
| `doubao` | `DOUBAO_SEARCH_API_KEY`（回退 `WEB_SEARCH_API_KEY`） | `TimeRange` 固定档/区间 |

补充：

- `perplexity` 走独立 Search API（`POST https://api.perplexity.ai/search`），不调 `/chat/completions`，`Answer` 恒为空。
- `perplexity` 可选参数（`providers.perplexity`）：`search_type` 只开放 `web`（默认）/`fast`（不开放 `people`）；`country` 是 2 位 ISO 3166-1 alpha-2 国家码（如 `US`，配置大小写不敏感，上送大写）；`search_language_filter` 是 ISO 639-1 语言码数组（如 `["en","zh"]`，最多 20 个、不可重复，上送小写去重）。校验失败（非法 `search_type`、非 2 位国家码、语言码超限/重复）保存即拒绝；其它后端配置这三个字段同样被拒。
- `kimi` 支持 `providers.kimi.base_url`，国际站填 `https://api.moonshot.ai/v1`（两站 Key 不通用）。
- `tinyfish` 无 key 走匿名 MCP，有 key 走 REST；上游不支持条数，网关本地截到 `max_results`；配置了 key 却失败时按失败分类处理，不静默降级匿名。
- `zhipu` 可选 `providers.zhipu.zhipu_engine`（默认 `search_pro`）；`metaso` 可选 `providers.metaso.metaso_scope`（默认 `webpage`）。
- 无 keyless 档的 14 个付费后端与 4 个模型内置后端在 key 为空时跳过该后端，不算失败。

### 模型内置（4 个，显式专用 EXPLICIT_ONLY）

| id | 规范环境变量 | 默认模型 | 默认 Base URL |
| --- | --- | --- | --- |
| `openai` | `OPENAI_API_KEY` | `gpt-6-luna` | `https://api.openai.com/v1` |
| `gemini` | `GEMINI_API_KEY`（回退 `GOOGLE_API_KEY`） | `gemini-3.8-flash` | `https://generativelanguage.googleapis.com/v1beta` |
| `claude` | `ANTHROPIC_API_KEY` | `claude-sonnet-5-5` | `https://api.anthropic.com/v1` |
| `grok` | `XAI_API_KEY` | `grok-4.2` | `https://api.x.ai/v1` |

- 只解析 citations/sources，**模型文本回答不填 Answer**；仍按查询计 1 次搜索费，上游 token 成本由管理员承担。
- 永不进入 `auto`、`multi` 默认集与 `provider_order`；只允许配置 `provider`、请求 `engine` 或 `explicit_engine_allowlist` 显式指定。
- `model`/`base_url` 均可在 `providers.<id>` 覆盖；单次超时取 min(45s, `timeout_ms`, 剩余总预算)。

## 4. provider / provider_order / auto / multi

- 普通链：`chain = [provider] + provider_order`，去重、移除 `disabled_providers`。
- `auto`：启用集合为 `provider_order`；CJK 查询头部偏好 `bing/baidu/aliyun/anysearch`，非 CJK 为 `bing/exa/tavily`；显式专用后端永不进入 auto。
- `multi`：并发执行请求显式 `engines`（必须在启用集合内）或 auto 路由前 `multi_max_engines` 个，按 URL 合并并输出 `seen_in`；multi 整体失败回退普通链。
- 带时间过滤时，支持时间过滤的后端排前；首选不支持则跳过（不拿无过滤结果兜底）并记 note；其余不支持者在链尾忽略过滤参数并记 note。
- 结果 0 条按 `invalid-response` 回退，不把空结果当成功。失败分类顺序：`quota` → `auth` → `bot-wall` → `transient` → `invalid-response` → `unknown`；`fallback_on` 默认六类全开，显式 `[]` 表示任何失败立即中止。HTTP 200 正文里的业务错误（`error` 字段 / 错误信封）按同一信号表归类（归一规则：小写、`_`/`-` 视作空格，`message` 与 `type`/`code`/`status` 字段一起参与匹配），命中限流文案时置 `RateLimited`（同后端不重试、按冷却时长跳过）；未命中任何信号仍为 `unknown`。模型内置 4 后端、`perplexity`、`zhipu`/`bocha`/`metaso` 与 `doubao` 信封均走此归类。

示例（仅启用 SearXNG + Tavily 回退）：

```json
{
  "provider": "searxng",
  "provider_order": ["searxng", "tavily"],
  "disabled_providers": [],
  "providers": {
    "searxng": {"searxng_mode": "local", "endpoint": "http://127.0.0.1:8888"},
    "tavily": {"credential_env": "TAVILY_API_KEY"}
  }
}
```

## 5. 时间过滤映射

客户端 `time_range` 接受固定档 `day/week/month/year`、单值 `hour`（最近 1 小时）、相对值（`12h/3d/2w/2mo/1y`，长单位同样接受）与绝对日期 `YYYY-MM-DD`；无法解析的值忽略并记 note。`hour` 在 perplexity 映射 `search_recency_filter=hour`，在只支持固定档的后端按 day 近似，在精确后端按 1 小时起点。

只支持固定档的后端按近似档：<=2 天 → day、<=14 → week、<=90 → month、否则 year；绝对日期在只支持固定档的后端按 7 天窗口近似。精确支持绝对日期的后端（exa/keenable/firecrawl/baidu/doubao）使用原日期。逐后端映射见第 3 节与方案 §3.9.5。

## 6. 缓存与隐私

- 进程内 LRU（上限 50 条），`cache_enabled` 默认 false；TTL 取 `cache_ttl_minutes`（0 等于关闭）。
- 缓存键含用户 ID、query、条数、时间过滤、语言、域名过滤、首选与实际链顺序；缓存不跨用户共享、不落盘；实际后端 ≠ 首选的条目 TTL 为配置值 1/5（最小 1s）。
- 命中按成功服务该查询计 1 次（与 dsh 一致）；缓存只存最终结果（域名过滤先于写缓存），失败不缓存。
- 冷却表与缓存都是进程级全局状态：一个租户触发的后端冷却会影响其他租户的选路；多副本部署各副本独立冷却。这是接受的多租户边界，不按用户隔离冷却。

## 7. 抓取、平台与视频

- 抓取（`/v1/search/fetch`、Kimi/CCR fetch）走 `service/search/fetch.go`：仅 http/https、5 跳重定向、逐跳 SSRF 复检；`fetch_allow_private` 默认 false；`fetch_timeout_ms` 默认 15000；`max_fetch_chars` 默认 20000。按域 Cookie 表只从 `fetch_cookie_map_env` 指定的环境变量读取（每行 `domain cookie-string`，`#` 注释），只随 https 发送、跨域重定向丢弃，不进 DB/日志。
- 平台搜索（github/v2ex/bilibili/reddit/hn/stackoverflow/wikipedia/npm/youtube/vimeo）默认全部禁用（`platforms: []`），需管理员逐个加入；每平台单次 15s 超时。响应体上限按形态分档：JSON API 1MB，HTML 整页（youtube/vimeo）4MB——YouTube 桌面结果页实测 1.2-1.9MB。`reddit`/`vimeo` 的匿名上游端点已对本部署出口直接拒绝（reddit `search.json` 返回 403 Blocked，vimeo 搜索页返回 403 CAPTCHA Challenge），这两个平台在上游错误或上游返回空结果时回落 `site:<host> <q>` 网页搜索（走网关回退链，只保留该 host 结果，note 说明）；回落失败则返回上游错误。回落 note 按成因分开：上游直接拒绝用 `was unavailable`（vimeo `upstream search was unavailable`、reddit `search api was unavailable`），上游正常返回但无匹配用 `returned no results`（vimeo 空 HTML 页为 `search page was empty`），排障时据此区分「出口被封/上游改版」与「查询本身没匹配」。回落查询固定用 `en` 语言（与平台自身上游的 `en-US Accept-Language` 一致），不继承部署语言——英文站点按 `zh-CN` 检索会 0 结果。
- 视频搜索需 `enable_video_search=true`，源为 Bing Videos / DDG Videos，15s，全空报 502。
- 搜索后端请求使用 `service.NewSearchBackendHTTPClient()`：继承代理与连接池、`Timeout` 置 0（由 context 控制单次与总预算）、拒绝跟随重定向（3xx 归 transient、不重试）。搜索后端不受 `fetch_setting.allowed_ports` 影响；该端口白名单只作用于抓取与 SearXNG 实例探测（`POST /api/option/search/probe`）。探测本机端口的实例时，需要在「系统设置 → 抓取设置」的 `allowed_ports` 中放行对应端口。

## 8. 管理端引擎测试与手册

- `POST /api/option/search/test`（RootAuth）：逐引擎 60s、整批 120s、并发 3；缺省测试所有已启用且非显式专用的后端；0 结果重试一次；不计费、不写消费日志、不受搜索端点限流。未配置 key 返回 fail 并指出缺哪个环境变量。
- `POST /api/option/search/probe`（RootAuth）：探测 SearXNG 候选实例，可把可达实例写入 `providers.searxng.endpoint`。
- `GET /api/option/search/manual?topic=engines`（RootAuth）：动态引擎清单（已启用、显式专用、auto/multi、免 key 后端）；公开端点 `GET /v1/search/manual` 对 `engines` 一律 404。

## 9. 合规、风险与边界

- **Bing/DDG 免费 HTML 抓取**可能违反其服务条款；Bing 在无结果时可能返回无关缓存的 SERP（适配器有相关性校验，判 0 结果）。默认不启用，加入 `provider_order` 即视为管理员接受风险。
- **免 key 匿名端点**（Tavily keyless、Firecrawl keyless、AnySearch、Exa/Keenable/Parallel MCP、TinyFish MCP）无官方 SLA，可能限流、改协议或下线；生产依赖它们必须配置回退链。
- **付费与模型内置后端**使用各自 API key，产生上游费用；模型内置引擎只返回引用 URL，模型回答被丢弃，但 token 成本仍由管理员承担。各后端 ToS 与计费口径以厂商文档为准。
- **平台与视频搜索**的公开 API/页面可用性与条款由管理员评估；Bilibili/Reddit/YouTube/Vimeo/Bing Videos/DDG Videos 可能反爬或改结构，失败按分类与 note 处理。
- **SearXNG public 池**属第三方 egress，需显式选择；local 为网关默认，避免未经同意把查询发给公网实例。
- 消费日志只记后端与失败链摘要（`provider=<actual> preferred=<preferred> class=<类别>`），不写 query 原文、不写密钥。

## 10. 来源与许可

- 适配器与移植逻辑：`dsh-union-search v0.11.0`，MIT，<https://github.com/drscrewdriver/dsh-union-search>（文件头保留归属）。
- `perplexity` 独立 Search API、`tinyfish` 匿名/带 Key 两档、`kimi` 国际站 `base_url`、搜索请求拒绝重定向、结果 URL 卫生与 429 提前冷却：参考 `guotree/magpie-websearch` v0.7.3（MIT）评估后按方案 M17 自主实现。
- 本项目新增代码按仓库 AGPL-3.0 许可发布。
