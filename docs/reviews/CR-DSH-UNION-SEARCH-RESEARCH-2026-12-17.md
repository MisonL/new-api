# dsh-union-search 聚合搜索插件调研与移植评估（2026-12-17）

> 目的：按用户要求调研 dsh 插件市场的聚合搜索插件 `dsh-union-search`，学习其多搜索后端整合经验，评估移植到 new-api 内置搜索方案（`docs/architecture/ai-tools-search-support-plan-v2.md`）的可行性与边界，并把多后端设计写入方案 v2.2。
>
> 结论先行：插件是 MIT 许可的 Node.js 实现，28 个引擎的统一路由、失败分类、冷却和回退链值得移植；但**不是直接 import 到 Go 网关**，而是按其后端契约在 `service/search` 里用 Go 重写适配器，并保留 MIT 归属。**免费 Bing HTML 抓取在本机实测被反爬/返回无关结果，只能作为可选后端，不能当默认稳定源**；默认仍用自建 SearXNG，免 key 的 JSON/MCP 端点（Tavily/Firecrawl/AnySearch/Exa/Keenable/Parallel）本机实测可用，但无官方 SLA，需显式启用并保留回退。
>
> 后续决定（2026-12-17，方案 v2.3）：用户要求"那个插件的所有支持实现，全部移植到我们的方案中"。本文件 §4.2/§4.3 的 v2.2 初次取舍已被 §7 全量移植决定取代；方案 v2.3 已纳入全部 28 个引擎、`auto`/`multi`、缓存、snippet 清洗、SearXNG 三态、平台/视频搜索、`advance_fetch` 全功能、手册与管理端引擎测试，并新增网关原生 `/v1/search*` 端点承载无客户端契约的能力。

## 1. 采样范围与版本

采样时间：2026-12-17。本机 dsh 0.2.2-rc.5（`/Users/mison/.nvm/versions/node/v24.22.1/bin/dsh`），`~/.dsh` 指向 `/Volumes/GLOWAY/dev-home/dsh`。

| 项 | 值 | 证据 |
| --- | --- | --- |
| 包名 | `dsh-union-search`（原名 `dsh-free-search`） | `~/.dsh/profiles/web/node_modules/dsh-union-search/package.json` |
| web profile 版本 | 0.11.0 | 同上 `"version": "0.11.0"`；`~/.dsh/profiles/web/package.json` |
| dsh-tui profile 版本 | 0.10.25 | `~/.dsh/profiles/dsh-tui/package.json` |
| 许可 | MIT | `package.json` `"license": "MIT"`；README:816 |
| 仓库 | <https://github.com/drscrewdriver/dsh-union-search> | `package.json` repository；README |
| 体积 | `lib/index.js` 6055 行 / 288 KB，`lib/client.js` 2764 行 / 167 KB，`lib/mcp_adapter.js` 193 行 | `wc -l` |
| 运行依赖 | `cheerio`、`turndown`、`@joplin/turndown-plugin-gfm`、`@deepseek-ai/schemastery` | `package.json` dependencies |
| 本机启用方式 | 两个 profile 的 `dsh.profile.bundles` 均含 `dsh-union-search`；`cordis.patch.yml` 中条目 id `web-search-free`，`provider: keenable`（web 与 tui 的 `searchProvider: ddg`） | `~/.dsh/profiles/web/package.json`、`cordis.patch.yml` |

注意：条目 id 仍是 `web-search-free`（历史兼容），包名是 `dsh-union-search`。本机配置把首选引擎设成了 `keenable`，不是插件默认的 `bing`。

## 2. 插件做了什么（读源码核实）

### 2.1 引擎清单与分组

`lib/index.js:95-99`：

- `FREE_ENGINES = ["ddg", "ddg-lite", "bing", "searxng", "anysearch"]`
- `ALL_ENGINES` 共 28 个：上述 5 个 + `exa`、`tavily`、`keenable`、`firecrawl`、`parallel`（无 key 可用，配 key 提额）+ `perplexity`、`serpbase`、`serply`、`deepseek-official`、`you`、`baidu`、`kimi`、`aliyun`、`doubao`、`zhihu_global`、`zhihu_site`、`zhipu`、`bocha`、`metaso`（需 key）+ `openai`、`gemini`、`claude`、`grok`（模型内置搜索，`EXPLICIT_ONLY_ENGINES`，不参与自动回退/auto）。
- 虚拟模式：`auto`（按查询语言与时间条件选路）、`multi`（并发前 3 个引擎并按 URL 合并去重）。

### 2.2 统一 Provider 与回退链

- 插件向宿主 `ctx.web.registerSearchProvider(provider)` 注册一个 provider（id 固定 `ddg`，见 `lib/index.js:4411-4416`、`:4920`）；实际用哪个引擎由配置 `provider` 决定（`:4430-4433`）。
- 引擎链构造（`:4478-4519`）：首选 → 其余已启用引擎（`EXPLICIT_ONLY_ENGINES` 不进自动链）→ 过滤禁用/冷却 → 逐个执行；总预算 30s（`:4521-4532`）。
- 回退提示写进结果 `content`（`Note: <preferred> failed (...), using <engine>.`，`:4751-4762`）；new-api 的客户端协议不插入该字段，只写日志与消费日志的 `Content`；v2.3 新增的网关原生通道 D 用独立 `Response.Note` 承载同类说明（方案 §3.3/§3.9.2）。
- 结果缓存：进程内 LRU 50 条，默认 5 分钟，fallback 条目 TTL 取 1/5（`:360-369`、`:4439-4454`、`:4764-4776`）。`multi` 失败回退单引擎链（`:4456-4476`）。

### 2.3 失败分类与冷却（值得移植）

`lib/index.js:101-168`：

| 类别 | 判定（错误文案/状态码） | 处置 |
| --- | --- | --- |
| `quota` | 402、`NO_MORE_CREDITS`、quota/billing/credits/balance 等 | 本进程内会话级冷却（`Infinity`），立即换下一个 |
| `auth` | 401/403、key invalid/unauthorized、未配置 key（未配置按跳过处理） | 会话级冷却，立即换下一个 |
| `bot-wall` | anti-bot/captcha/unusual traffic/robot check/rate-limited | 冷却 60s |
| `transient` | 超时、5xx、网络错误；429/限流单列 | 非 429 的 transient 同引擎重试一次再回退；429 冷却 60s 不重试 |
| `invalid-response` | 解析失败、0 结果、结构变化 | 不冷却，照常回退；`fallbackOn` 未包含时中止 |
| `unknown` | 其余 | 照常回退 |

- `fallbackOn` 配置决定哪些类别允许触发回退，默认六类全开；`[]` 表示任何失败都中止（`:110-118`、`:4801-4814`）。
- 冷却只在进程内（`engineCooldowns` Map，`:108`），重载/重启清空；成功即解冻（`:4743`）。
- 缺 key、被禁用、不支持时间过滤不算失败，直接跳过/换引擎（`:4574-4736`、`:4484-4491`）。

### 2.4 免费 Bing 的具体实现

`lib/index.js:574-606`：

- 端点：`GET https://www.bing.com/search?q=<query>&mkt=<bingMarket>&adlt=<off|moderate|strict>`（常量 `:38`）。
- 请求头：浏览器 `User-Agent`（`:57-59`）与 `Accept-Language`；`mkt` 显式配置时按 market 反推语言，否则按语言档案（`:64-89`、`:576-582`）。
- 抓取：单次 12s 超时，3 次重试、间隔 1.5s（`:442-486`）。
- 解析：正则匹配 `<li class="b_algo"...>...</li>`，每块取第一个 `https?://` 链接、`<h2>` 内标题、`<p>` 摘要（`:588-600`）。
- **相关性校验**（`:553-572`）：Bing 在查询无结果时会返回无关的缓存 SERP。用查询 token 与结果文本是否重叠判定：CJK 取 1-2 字及二元组，拉丁/数字取长度 >=2 的词；无重叠返回 0 结果，交给回退链。
- 不支持时间过滤（`TIME_ENGINES` 不含 `bing`，`:172`）。

### 2.5 其余免 key 后端的实现方式

| 引擎 | 端点与鉴权 | 关键实现位置 |
| --- | --- | --- |
| `searxng` | `GET {endpoint}/search?format=json&q=&language=&time_range=`；公网池/本地/自定义三态互斥；自定义 >=2 实例并发双发并按 URL 合并 | `:609-827`（`searxngOnce` `:678-736`，`mergeSearxngPair` `:740-751`） |
| `ddg` / `ddg-lite` | `GET html.duckduckgo.com/html/` 或 `lite.duckduckgo.com/lite/`；`adlt` 安全搜索、`df` 时间过滤、`kl` 区域；检测 202 与 anomaly/captcha | `:488-547`、`:465-468` |
| `anysearch` | `POST https://api.anysearch.com/v1/search`，`{query,max_results}`，可选 `Authorization: Bearer` | `:1436-1489` |
| `exa` | 有 key：`POST https://api.exa.ai/search`（Bearer，`contents.highlights`）；无 key：`POST https://mcp.exa.ai/mcp` JSON-RPC `tools/call` `web_search_exa`，解析 SSE 文本 `Title:/URL:/Published:/Highlights:` | `:1492-1556`、`:1992-2041` |
| `tavily` | `POST https://api.tavily.com/search`；有 key 用 Bearer，无 key 加 `x-tavily-access-mode: keyless`；`search_depth: "basic"`，`time_range` 只认固定档 | `:2044-2095` |
| `firecrawl` | `POST https://api.firecrawl.dev/v2/search`，key 可选；`tbs` 支持 `qdr:d/w/m/y` 与 `cdr:1,cd_min:M/D/YYYY` | `:2098-2160` |
| `parallel` | 有 key：`POST https://api.parallel.ai/v1/search`（`x-api-key`，`advanced_settings.source_policy.after_date`）；无 key：`POST https://search.parallel.ai/mcp` `web_search`，时间过滤退化为 objective 里的新鲜度提示 | `:2163-2307` |
| `keenable` | 有 key：`POST https://api.keenable.ai/v1/search`（`x-api-key`，`{query,mode:"realtime",published_after?}`）；无 key：`POST https://api.keenable.ai/mcp` `search_web_pages`，解析文本 `Title:/URL:/Snippets:` | `:2318-2427` |

### 2.6 时间过滤、路由与合并

- `parseTimeRange`（`:317-339`）：固定档 `day/week/month/year`、相对值 `12h/3d/2mo/1y`、绝对日期 `YYYY-MM-DD`；`approximateTimeRange`（`:341-346`）把自定义天数映射到最近似固定档（`<=2 → day`，`<=14 → week`，`<=90 → month`，否则 `year`）。
- `TIME_ENGINES`（`:172`）：tavily、exa、keenable、firecrawl、parallel、searxng、ddg、ddg-lite、baidu、doubao、zhihu_global、zhipu、bocha；带时间过滤时这些引擎排到链前（`:4485-4491`）。
- `auto` 路由（`:214-241`）：CJK 查询头部 `["bing","baidu","aliyun","anysearch"]`，非 CJK 头部 `["bing","exa","tavily"]`；有自定义 `fallbackOrder` 时按自定义顺序过滤。
- `multi` 合并（`:5182-5286`）：并发前 3 个已启用引擎，按规范化 URL（scheme + 小写 host + 去尾斜杠 pathname + search + hash）去重；保留首个 title/snippet/publishedAt；按 `seenIn` 数量降序、首次出现顺序升序排序，截断到 limit。

### 2.7 抓取（advance_fetch）里值得借鉴的部分

`advanceFetch`（`:1339-1427`）与宿主同款的网页转 Markdown 链路：

- SSRF 地址门：协议仅 http/https，回环/私网/保留地址/云元数据拒绝；逐跳复检，重定向限 5（`:1232-1287`、`:1349-1350`）。
- 响应解码：`Content-Type charset → BOM → 前 2KB <meta charset> → utf-8`，`gb2312/gbk` 映射 `gb18030`（`:1296-1315`）。
- 反爬挑战页识别：200 状态 + 挑战文案 + 近空正文（<1500 字符）判失败（`:1289-1291`）。
- Markdown 转换、相对链接绝对化、跟踪参数剥离（`utm_*`/`gclid`/`fbclid`/`mc_eid`/`igshid`）、截断上限 20k/60k（`:829-1155`、`:978-1010`）。
- 凭据化抓取：自定义 UA/Referer、按域 Cookie 表（`:1317-1336`、`:1351-1353`）。这部分涉及在配置里存 Cookie，**不建议移植到网关**。

### 2.8 配置、密钥解析与其他

- `Config` schema（`:4042-4112`）：`provider`、`disabledEngines`、`fallbackOrder`、`fallbackOn`、`cache`、`cacheTtl`、`bingMarket`、`region`、`safeSearch`、`searxngInstances`、`searxngMode`、`searxngLanguage`、各引擎 key 字段、模型名与 Base URL 等。
- 密钥解析优先级（`:4372-4384`）：dsh 凭据中心 `~/.dsh/.credentials.yaml` > 插件设置 > 环境变量；环境变量名表在 `KEY_REF_MAP`（`:4016-4036`）。
- 系统提示词注入（`:5920-5945`）与不可信内容边界 `<untrusted-web-content>`（`:398-409`）：这是 dsh 作为 agent 宿主的做法，new-api 作为网关不复制。

## 3. 本机实测（2026-12-17，无代理环境变量）

以下命令均带超时，直接从本机出口发起；结果只代表本机，不代表生产容器出口。

| 目标 | 命令要点 | 结果 |
| --- | --- | --- |
| Bing HTML | `curl --max-time 12 -A <Chrome UA> -H 'Accept-Language: zh-CN,zh;q=0.9,en;q=0.8' 'https://www.bing.com/search?q=new-api&mkt=zh-CN&adlt=off'` | HTTP 200，88,905 字节，0.50s，`class="b_algo"` 计数 0，标题 `new-api - 搜索`，页面含 `PoWChallengeSolver`/challenge 引用；换 UA + `form=QBLH` 重试 12s 超时（curl exit 28，0 字节） |
| Bing RSS | `curl ... 'https://www.bing.com/search?format=rss&q=new-api+gateway&mkt=zh-CN'` | HTTP 200，5,943 字节；返回的 item 全是与查询无关的知乎/OpenCode 内容（`looksRelevant` 会判 0 条）；RSS 版权声明写"除非出于个人非商业用途在 RSS 聚合器中呈现必应结果，其他使用需微软书面许可" |
| DuckDuckGo HTML | `curl ... 'https://html.duckduckgo.com/html/?q=new-api+gateway&adlt=-1'` | HTTP 202，15,108 字节，0.31s，`result__a` 计数 0，`anomaly` 命中 67 次（反爬验证页） |
| Tavily keyless | `POST https://api.tavily.com/search`，头 `x-tavily-access-mode: keyless` | HTTP 200，0.88s，返回 2 条结果 |
| Firecrawl keyless | `POST https://api.firecrawl.dev/v2/search`，无 Authorization | HTTP 200，1.82s，返回 2 条结果，`creditsUsed: 2` |
| AnySearch | `POST https://api.anysearch.com/v1/search`，无 Authorization | HTTP 200，1.34s，`code: 0`，返回 2 条结果 |
| Exa MCP | `POST https://mcp.exa.ai/mcp` JSON-RPC `web_search_exa` | HTTP 200，SSE `event: message` + `data:`，含 `Title:/URL:/Published:/Highlights:` 文本 |
| Keenable MCP | `POST https://api.keenable.ai/mcp` JSON-RPC `search_web_pages` | HTTP 200，返回 `Title:/URL:/Acquired:/Snippets:` 文本 |
| Parallel MCP | `POST https://search.parallel.ai/mcp` JSON-RPC `web_search` | HTTP 200，返回 JSON 文本 `{search_id, results:[...]}` |

结论：

1. 本机出口上，**Bing HTML 与 DDG HTML 均不可用**（Bing 返回 0 结果或无关结果，DDG 202 反爬）；Bing RSS 虽然 200 但结果无关且有非商业用途限制。免费 HTML 抓取只能作为可选后端，必须配合相关性校验与回退。
2. 免 key 的 JSON/MCP 端点（Tavily/Firecrawl/AnySearch/Exa/Keenable/Parallel）本机均 200；但它们是匿名额度/非正式契约，可能限流、变更或关闭，不能作为唯一后端。
3. SearXNG 本机仍未运行（2026-12-16 复核 8888 无监听），阶段 0 仍需从零起自建实例。

## 4. 移植决策

### 4.1 直接移植 vs 重写

`dsh-union-search` 是 Node.js 包，依赖 dsh 宿主 `ctx.web`/`ctx.settings` 与 `cheerio`/`turndown`；new-api 是 Go 网关，**不能直接加载**。可行做法是按其行为契约在 `service/search` 用 Go 重写：

- 后端适配器的 HTTP + JSON 解析用 Go 标准库即可；HTML 抽取与 `advance_fetch` 全量转换按方案 §3.9.9 新增 `cascadia` 与 `html-to-markdown/v2`（见 §7 全量移植范围），`golang.org/x/net/html` 与 `golang.org/x/text` 已在 `go.mod`。新增依赖须审计版本、许可证与漏洞。
- 需要保留 MIT 归属：在移植的适配器文件头注明来源（`dsh-union-search v0.11.0, MIT, https://github.com/drscrewdriver/dsh-union-search`），并在 `docs/operations/search-backend.md` 的"来源与许可"一节列出。

### 4.2 移植到 new-api 的部分（v2.2 初次范围；v2.3 全量范围见 §7）

> 以下 1-7 为 v2.2 初次决策记录；v2.3 已把模型内置引擎、平台/视频搜索、缓存、multi、Cookie 抓取、snippet 清洗等全部纳入，并把 fetch 重定向上限统一为 5 跳，见 §7。

1. **Provider 注册表 + 回退链**：首选后端失败按 `provider_order` 换下一个；失败分类与冷却照搬语义（会话级冷却 `quota`/`auth`、60s `bot-wall`/429、`transient` 重试一次、`invalid-response` 不冷却）。
2. **Bing 免费 HTML 适配器**：端点、`mkt`/`adlt`、3 次重试、`b_algo` 解析、查询 token 相关性校验全部按插件实现移植；作为可选后端，默认不启用。
3. **DDG/DDG Lite 适配器**：同上，可选。
4. **免 key/可选 key 后端**：anysearch、exa、tavily、keenable、firecrawl、parallel；每个支持"有 key 走正式接口，无 key 走 keyless/MCP 匿名档"。
5. **时间过滤映射**：`Options.Recency` + `Options.PublishedAfter` 到各后端的参数映射（SearXNG `time_range`、DDG `df`、Tavily `time_range`、Firecrawl `tbs`、Exa `startPublishedDate`、Keenable `published_after`、Parallel `source_policy.after_date`）。
6. **抓取增强**：字符集探测（GBK/GB2312→GB18030）、反爬挑战页识别、Markdown 转换上限；SSRF 与重定向继续用 new-api 既有框架；**v2.3 已把 fetch 统一为 5 跳逐跳校验**，既有框架默认 10 跳只描述现状、不适用于 `search.Fetch`（见 §7）。
7. **SearXNG 多实例（阶段 6 可选）**：dsh 在自定义实例列表 >=2 时并发双发并按 URL 合并；new-api 阶段 1 只做单实例 `endpoint`，多实例合并留阶段 6 评估（需扩展 `endpoints` 列表）。

### 4.3 v2.2 初次不移植项（已被 §7 全量移植取代）

> 以下为 v2.2 初次取舍记录；2026-12-17 v2.3 已全部纳入方案，处置见 §7。

| 项 | 原因 |
| --- | --- |
| `openai` / `gemini` / `claude` / `grok` 模型内置搜索 | 不是纯搜索后端：需要模型 key、按 token+按次计费、返回模型生成的回答而非纯结果；new-api 已有模型渠道路由，不能塞进本地搜索后端 |
| `platform_search` / `video_search` | dsh agent 工具（GitHub/V2EX/B站/YouTube 等），不是客户端搜索端点契约；网关不暴露这些工具 |
| 跨请求结果缓存（LRU 50 / 5 分钟） | 多租户网关跨用户共享缓存涉及隐私与计费口径（缓存命中是否收费）；v1 不做，阶段 6 如需按 token/用户维度另评估 |
| `multi` 并发合并模式 | 会放大网关侧上游调用次数与费用；作为阶段 6 可选项，不默认开启 |
| 凭据化抓取（按域 Cookie、自定义 UA/Referer） | 在配置里存 Cookie 违反密钥不入库的约束；UA 固定默认即可 |
| 结果 `Note:` 回退提示、`<untrusted-web-content>` 边界 | 客户端协议不插入 `Note`，网关在日志与消费日志 `Content` 记录实际后端；通道 D 用 `Response.Note` 输出回退/禁用说明；不嵌边界标签，由客户端负责提示边界 |
| `snippet` 噪音清洗（`cleanSnippet`） | 会静默改写上游摘要，且各客户端对摘要展示不同；v1 原样返回（可截断到配置上限，另行设计） |

### 4.4 风险与边界

- **合规**：Bing/DDG HTML 抓取可能违反其服务条款；Bing RSS 版权声明明确限制为个人非商业 RSS 聚合器使用。因此免费 HTML 后端只能作为管理员显式启用的可选源，文档必须写明风险；默认只启用 SearXNG。
- **稳定性**：免 key 匿名端点（Tavily keyless、Firecrawl keyless、AnySearch、Exa/Keenable/Parallel MCP）没有官方 SLA，可能限流、改协议或下线；本机 2026-12-17 可用不等于生产长期可用。必须有回退链与失败分类，不能把某一个免 key 源当唯一后端。
- **多实例冷却**：dsh 的冷却是进程内 Map；new-api 多副本部署时各副本独立冷却/重试。v1 接受该语义（与 dsh 相同），不引入 Redis 全局冷却。
- **默认 egress**：网关默认只启用 `searxng`，管理员把其他后端加入 `provider_order` 或 `explicit_engine_allowlist` 才会把用户查询发给第三方；请求显式 `engine`/`engines` 也必须落在该集合内，不能绕过；这是与 dsh 本机单用户场景的关键差异，必须写进配置校验与文档。
- **响应体与错误**：所有后端响应体走 `common.ReadAllWithLimit`（1MB，超限报错）；上游错误体不回显客户端，日志脱敏（`common.MaskSensitiveInfo`）。

## 5. 写入方案的位置

- `docs/architecture/ai-tools-search-support-plan-v2.md` 升级为 v2.2：
  - 新增 §0.3 多后端扩展决策表（M1-M7；v2.3 重编号并扩展为 M1-M16）；
  - §3.1 Provider 接口拆分 Fetch、增加注册表；
  - §3.2 配置改为 `provider` + `provider_order` + `disabled_providers` + `providers` + `fallback_on` + `total_timeout_ms`；
  - 新增 §3.9 多后端路由、失败分类、密钥解析与不移植清单；
  - §3.5 计费口径改为"每个客户端查询成功服务一次，回退尝试不重复计费"；
  - §3.6 补 egress 默认关闭与抓取增强；
  - §4/§5/§6 同步文件、阶段（新增阶段 1b）与未验证项。
- `docs/architecture/ai-tools-search-support-handoff.md` 同步阶段与陷阱。
- v2.3 全量移植同步：§0.3 增加 M8-M16；§3.1 扩展 `Response`/`FetchOptions`/平台与视频入口；§3.2 配置表扩展全部后端、缓存、抓取、平台字段；§3.3 新增通道 D 网关原生 `/v1/search*` 与管理端引擎测试；§3.5/§3.6 补缓存命中计费、Cookie 环境变量、allow_private、5 跳；§3.9 重写为 3.9.1-3.9.12；§4/§5/§6 更新文件、阶段与未验证项。

## 6. 未覆盖

1. 未从生产容器出口复测 Bing/DDG/免 key 端点；本机结果不能替代生产验收。
2. 未逐个核对付费引擎（Perplexity/DeepSeek 官方/Kimi/Aliyun/Doubao/Baidu/Bocha/Zhipu/Metaso/Zhihu/You/SerpBase/Serply）与模型内置引擎（OpenAI/Gemini/Claude/Grok）的当前上游契约；阶段 5 实施前逐个抓包确认。
3. 未验证 dsh-union-search 后续版本（>0.11.0）的端点与解析是否变化；移植后按固定版本快照记录，不自动跟随。
4. 未验证 Bing HTML 解析在 Go 正则下的边界（超大 HTML、属性引号变体、`b_algo` 结构变化）；阶段 1 用 fixture 覆盖并保留相关性校验。
5. 未实测 10 个平台与视频搜索端点/页面的当前可达性与字段结构；阶段 1b 从目标出口复测。
6. 未引入/验证 Go 的 HTML→Markdown 与 CSS selector 库（`html-to-markdown/v2`、`cascadia`）与 dsh turndown 规则的一致性；实施前审计许可证与漏洞并用 golden 用例校验。

## 7. 全量移植决定（2026-12-17，方案 v2.3）

用户要求把 `dsh-union-search` 的全部支持实现移植进方案。以下为全量范围与 new-api 适配口径。

### 7.1 全部纳入的能力

1. **28 个引擎**（v2.4 按 §8 增至 29 个，`perplexity` 改独立 Search API）：首批 10 个（searxng、bing、ddg、ddg_lite、anysearch、exa、tavily、keenable、firecrawl、parallel）、付费 14 个（perplexity、deepseek_official、serpbase、serply、you、baidu、kimi、aliyun、zhihu_global、zhihu_site、zhipu、bocha、metaso、doubao）、模型内置 4 个（openai、gemini、claude、grok，`EXPLICIT_ONLY`）。模型内置引擎的默认模型与 Base URL 可在 `providers.<id>.model`/`base_url` 覆盖；模型回答按插件现状丢弃、网关 `Answer` 不填，只把引用 URL 转 `Result`；永不进入 auto/multi 默认集与 `provider_order`。
2. **虚拟模式**：`auto`（CJK/非 CJK 头部 + 时间过滤优先 + 排除显式专用）与 `multi`（并发前 `multi_max_engines` 或显式 engines，按规范化 URL 合并、`seen_in` 排序、失败回退单引擎链）。
3. **缓存与结果清洗**：进程内 LRU 50、TTL 0-5 分钟、回退条目 TTL/5；多租户适配为缓存键含用户 ID、`cache_enabled` 默认 false、命中计 1 次；snippet 噪音清洗（300 字、doubao 2000 字）。
4. **SearXNG 三态**：local/custom/public 严格互斥；custom >=2 并发双发合并；语言检测与 `searxng_language` 锁定；infoboxes 与 answers 聚合。
5. **平台搜索 10 个**（github、v2ex、bilibili、reddit、hn、stackoverflow、wikipedia、npm、youtube、vimeo；vimeo 空结果回落 `site:vimeo.com`）与**视频搜索**（bing videos、ddg videos；合并去重、全空报错）。
6. **advance_fetch 全量**：GFM Markdown（dsh 同款规则与后处理）、`selector`/`fields`、`mode=text`、字符集探测（GB18030）、挑战页 200 判失败、相对链接绝对化与跟踪参数剥离、RSS/Atom 与 JSON 透传、frameset/JS 壳 note、`smartTruncate`（默认 20000/上限 60000）、5 跳逐跳 SSRF、UA/Referer、按域 Cookie、`allow_private`。
7. **手册与测试**：`GET /v1/search/manual` 仅承载静态手册主题，动态 engines 清单放 RootAuth 的 `GET /api/option/search/manual`；`POST /api/option/search/test`（RootAuth）承载单引擎/全引擎测试（runEngineTest/runEngineTests），`/api/option/search/probe` 承载实例探测。

### 7.2 新增网关原生 API（通道 D）

插件工具（advanced_search、multi_search、platform_search、video_search、advance_fetch）在 dsh 里由宿主工具系统暴露；new-api 是网关，没有 agent 工具注册表，因此新增 `/v1/search`、`/v1/search/platform`、`/v1/search/video`、`/v1/search/fetch`、`/v1/search/manual`（`enable_search_api` 门控，fetch 另需 `allow_fetch`），与通道 A 同鉴权/限流/64KB/计费（manual 不计费）。`/v1/search` 的 `engine` 支持 28 个 id 与 auto/multi；响应含 `provider`/`results`/`answer`/`note`/`truncated`，multi 结果含 `seen_in`。

### 7.3 安全与多租户适配（与 dsh 本机单用户的差异）

- 密钥只从环境变量读（`credential_env` 或规范名）；不引入 dsh 凭据中心与设置页存 key。
- 按域 Cookie 表只从 `fetch_cookie_map_env` 指定的环境变量读（逐行 `域名 cookie串`），不存 DB；`fetch_cookie_enabled`/`fetch_cookie_groups` 控制用户组，仅 https 发送、按 host 匹配（域名小写化、剥前导点）、跨域重定向丢弃、不进日志；未授权组命中条目返回 403。
- `fetch_allow_private` 默认 false；`EnableSSRFProtection=false` 且未开启时 fetch fail-closed，且不继承全局 `AllowPrivateIp`；开启后走独立 validator/transport，仅放宽私网地址门，协议、端口白名单、5 跳、1MB 与 `fetch_timeout_ms` 不变。
- 缓存默认关闭且按用户隔离，键含 language、域名过滤、显式 engines 与实际首选；空租户禁用；命中计 1 次搜索费。
- 默认 egress 仍只启用 `searxng`；其他后端（含免 key、付费、模型内置）需要 `provider`/`provider_order`/`explicit_engine_allowlist` 显式配置，请求 `engine` 也不能绕过该集合；平台默认 `[]` 全禁用，视频默认 `enable_video_search=false`。
- 模型内置引擎的上游 token 成本由管理员承担，网关按 M2 每查询计 1 次搜索费；文档写明。

### 7.4 host 专属胶水

`blockSystemSearch`、系统提示词注入、首触指导、`/ws` TUI 命令、settings bridge、旧 `settings.yaml` 迁移、npm 版本检查与 `<untrusted-web-content>` 边界属于 dsh 宿主机制，不复制到网关；映射到 `provider`/`disabled_providers`/`allow_fetch` 配置、前端设置页、现有 option API、`/api/option/search/test`、`/api/option/search/probe`、`/api/option/search/manual`、`/union-search-engine` 前端入口与文档（方案 §3.9.11）。网关不注入提示词、不嵌边界标签，`Note` 只进通道 D 响应。

### 7.5 未验证项

全量移植新增的未验证项见方案 §6 第 20-25 条（平台/视频可达性、Go 转换库一致性、缓存多副本与隐私、Cookie 环境变量与 allow_private 部署、模型内置成本口径、管理端测试的真实调用）。

## 8. 同类插件对照：guotree/magpie-websearch（2026-12-17，方案 v2.4）

用户给出 <https://github.com/guotree/magpie-websearch>，要求评估。本节记录已读内容、与现有 28 个后端的关系，以及 v2.4 的取舍（方案 M17）。

### 8.1 采样与证据

- 仓库 `guotree/magpie-websearch`，npm 包 `@guotree/magpie-websearch` v0.7.3，MIT，Node ≥ 20.3；Magpie 宿主插件（`magpie plugin add`），自身无 UI，密钥由 Magpie 管理；`src/` 只有 `core.mjs`、`mcp`、`providers`。
- 已读文本：`README`、`PROVIDERS.md`、`docs/technical-reference.md`、`package.json`；**未读取 `src/` 源码，未调用任何上游 API**。本节所有端点、字段与上限均为文档引用，未经复现。
- 声明 21 个通道（REST 与 MCP 混合）：AnySearch、Bocha、Jina、Kagi、Keenable、Linkup、Metaso、Moonshot、Moonshot CN、Ollama、Parallel、Perplexity、Querit、SerpApi、Serper、StepFun、TinyFish、Z.ai、Z.ai Coding Plan、Zhipu、Zhipu Coding Plan。AnySearch、Keenable、Parallel、TinyFish 免 Key。

### 8.2 与现有 28 个后端的交集

重叠 8 个：`anysearch`、`bocha`、`keenable`、`metaso`、`parallel`、`perplexity`、`zhipu`、Moonshot（即本方案的 `kimi`）。Magpie 新增 13 个：Jina、Kagi、Linkup、Ollama、Querit、SerpApi、Serper、StepFun、TinyFish、Moonshot 国际站、Z.ai 国际站、Z.ai Coding Plan、Zhipu Coding Plan。

### 8.3 吸收的部分（v2.4 M17）

1. **Perplexity 改用独立 Search API**：`POST https://api.perplexity.ai/search`，`results[]` 直出，支持 `search_type`（web/fast）、`search_recency_filter`（含 `hour`）、`country` 与语言过滤。原 dsh 移植走 `/chat/completions`（`sonar` 模型），依赖模型回答与 `citations[]`，与本方案"按成功服务的客户端查询计费、模型内置引擎不填 `Answer`"不一致，故替换。
2. **Kimi 国际站**：`api.moonshot.ai/v1/tools/search` 与国内站 Key 不通用；方案给 `kimi` 增加 `base_url`，默认国内站端点。
3. **TinyFish**：免 Key 匿名 MCP（`agent.tinyfish.ai/mcp`，`X-TinyFish-Access-Mode: keyless`）或带 Key REST（`X-API-Key`），按方案注册表口径登记为 `tinyfish`，总数 28 增至 29。
4. **搜索请求拒绝重定向**：Magpie 全部搜索请求 `redirect: "error"`；方案对搜索后端请求一律不跟随 3xx。
5. **结果 URL 卫生**：只收绝对 http(s)，拒绝内嵌凭据、C0/C1、双向控制符、行分隔符、超长 URL；先过滤再截断。
6. **429 冷却时长**：优先 `Retry-After`，其次 `X-RateLimit-Reset`，缺省 60s；比固定 60s 更准确。
7. **自定义端点校验**：Magpie 把自定义地址当完整端点、不追加路径，并拒绝凭据、查询串、fragment；本方案的 `base_url` 是 API 基址（模型内置 4 个与 `kimi` 共用），因此只吸收其拒绝凭据、查询串、fragment 的部分，并在 §3.2 写明“只追加该后端固定接口路径、不追加用户可控路径”的差异。

### 8.4 未吸收的部分与理由

| 通道/做法 | 理由 |
| --- | --- |
| Jina、Kagi、Linkup、Ollama、Querit、Serper、StepFun、Z.ai 国际站 | 付费厂商通道，契约需逐个抓包；方案 §6 第 17 条已把付费后端契约确认放在阶段 5，本次不扩大未验证面。可在后续增量按 §3.9.1 同口径接入 |
| SerpApi | 官方只支持 URL 查询参数 `api_key`，与"密钥不进 URL、日志、错误"的约束直接冲突 |
| Z.ai / Zhipu Coding Plan MCP | 作者自标实验性；Streamable HTTP MCP 会话（initialize/tools/list/tools/call/DELETE），消耗套餐积分，与标准 Key 不通用 |
| Moonshot 国际站作为独立通道 | 用 `kimi.base_url` 覆盖，不新增 id |
| Magpie 宿主胶水（`magpie search add`、设置页、展示名） | 属 Magpie 宿主机制，与 dsh 结论一致 |

### 8.5 未验证与边界

- 本节 1-3 项的端点、字段与鉴权来自 Magpie v0.7.3 文档，未在本机调用；方案 §6 第 26 条已登记为未验证项，阶段 5 与阶段 1 验收分别抓包确认。
- Magpie 自身版本会演进（v0.7.3），不自动跟随；后续如需扩展，按方案 §3.9.1 的同一张表和同一套验收追加，不另起注册表。
- 本轮只改了方案与文档，未改生产代码。
