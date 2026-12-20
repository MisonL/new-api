# CR-AI-TOOLS-SEARCH 阶段 5 收尾与 P3 修复（2026-12-19 至 2026-12-20）

方案依据：`docs/architecture/ai-tools-search-support-plan-v2.md`（v2.4）§3.9.7 视频搜索、§3.9.8 平台搜索与 §3.9.10 抓取。分支 `feat/search-backend-p3`（worktree `/Volumes/GLOWAY/code/new-api/ai-tools-search`，base `origin/dev` = `ebcdf8e2e`）。

本轮定位：阶段 5 交付后，在隔离环境对 29 后端与 10 平台做真实上游联调时暴露的三处上游漂移，加上两条只做观测不改动代码的边界记录（MRRL 计数口径、反爬挑战页可达性）。所有修复以先红后绿的方式落地，隔离环境实测复核。

## 提交

| 提交 | 内容 |
|---|---|
| `89ae88345` | perplexity 可选参数（`search_type`/`country`/`search_language_filter`）与 HTTP 200 正文错误归类（阶段 5 P3 收尾） |
| `2e4c27b8d` | 视频搜索上游漂移：Bing 表单码 `FORM=QBLH`、DDG 条目地址回退 `content` |
| `82030238e` | 平台整页响应体分档上限（HTML 整页 4MB），修复 youtube 平台恒定失败 |
| `bf624a63a` | reddit/vimeo 上游不可用时回落 `site:` 网页搜索，含回落语言固定与 note 分因 |

## 修复一：视频搜索上游漂移（`2e4c27b8d`）

两处上游结构漂移都让纯 HTTP 抓取拿不到结果，且都表现为「HTTP 200 但 0 条」而非报错：

- **Bing 视频搜索**：只有在请求携带自家表单码时才服务端渲染完整卡片列表。缺失时（`www.bing.com?scope=video` 的 `<form action="/videos/search">` 隐藏域 `form=QBLH`）zh-CN 市场首页仅返回 1 张 `vrhm` 卡片，其余靠 JS 懒加载。修复：请求参数补 `FORM=QBLH`。
- **DDG 视频搜索**：`v.js` 的 `results[]` 已不再带 `url` 字段，页面地址挪到 `content`（绝对 http/https）。只认 `url` 的实现在线上恒为 0 条。修复：地址在 `url` 缺失时回退 `content`，`content` 非绝对地址时跳过（不能当 URL 用）。

回归测试 `service/search/video_upstream_drift_test.go` 两条，分别钉住「Bing 必须带表单码」与回退语义（含「既有 url 时优先用 url」与「普通说明文字必须跳过」）。隔离环境实测 bing 3 条、ddg 3 条（HTTP 200）；反向验证去掉修复后两条回归均变红。

## 修复二：平台整页响应体上限（`82030238e`）

**问题**：youtube 平台恒定失败。根因不是解析逻辑，而是共用上限——搜索后端与抓取共用的 1MB 上限（`maxResponseBytes`）挡不住真实的 YouTube 桌面结果页。

**实测**：YouTube 桌面结果页 1.25MB–1.92MB（跨多个查询取样，含中文查询），移动端页虽小但不含 `videoRenderer`（切换到移动页面的方案因此排除）。实测 1.598MB 与 1.59MB 两次仍超 1MB，确认不是偶发。

**修复**：按响应形态分档。JSON API 平台（github/v2ex/bilibili/reddit/hn/stackoverflow/wikipedia/npm）沿用 1MB；HTML 整页平台（youtube/vimeo）用 4MB（约最大实测值的 2 倍余量）。`platformGet` 拆出 `platformGetLimited(ctx, id, target, headers, limit)`，超限仍由 `common.ReadAllWithLimit` 报错，不静默截断。

**回归**：`TestSearchYoutubeLargePage`（约 1.3MB padding + `ytInitialData` 必须解析出结果）与 `TestSearchPlatformRejectsOversizedPage`（超 4MB 必须报 `ClassInvalidResponse`）。反向验证：去掉修复后第一条测试以 `invalid-response (status 200)` 变红，与线上现象同因。

## 修复三：reddit/vimeo 上游不可用时回落（`bf624a63a`）

**问题**：两平台的匿名上游端点已对网关出口直接拒绝，原实现恒定失败：

| 平台 | 上游端点 | 实测响应 |
|---|---|---|
| reddit | `old.reddit.com/search.json` | 403 "Blocked"（换 UA 形状无效；RSS 端点 404 或跳登录） |
| vimeo | `vimeo.com/search?q=` | 403 CAPTCHA Challenge |

dsh 原实现只把「抓不到结果」当回落条件，上游改为直接拒绝后，这两个平台恒定失败。

**修复**：

- 新增 `platformSiteFallback`：走网关自己的回退链做 `site:<host> <q>` 网页搜索，只保留该站点 host 的结果。上游**错误**或上游**返回空结果**时都回落；回落本身失败则返回上游错误，不伪造空结果。
- 回落查询语言固定 `en`，与平台自身上游请求的 `en-US Accept-Language` 一致。实测 searxng 对 `site:vimeo.com golang tutorial`：`zh-CN` 返回 0 条、`en` 返回 20 条——继承部署语言会让英文站点在中文部署下恒 0 结果。修复前先用失败断言钉住这个 bug。
- 回落 note 按成因分开：上游直接拒绝（`was unavailable`）与上游返回空结果（`returned no results` / `search page was empty`）。两者排障方向相反（出口被封 vs 查询本身没匹配），共用一句文案会把上游封锁误读成查询无内容。

**隔离环境实测**（真实上游，非 mock）：

```
platform=reddit  http 200  results 5  note "reddit search api was unavailable - used a site:reddit.com web search instead"
platform=vimeo   http 200  results 5  note "vimeo upstream search was unavailable - used a site:vimeo.com web search instead"
platform=youtube http 200  results 5  note （无回落，直接命中上游）
```

## 观测一：MRRL 计数口径（只观测，未改代码）

阶段 3 清单第 17 条要求的「发送一次 `/v1/search` 后确认不消耗模型请求配额」边界核对。隔离环境实测（`ModelRequestRateLimitEnabled=true`、`Count=10`、`SuccessCount=1000`、`Duration=1` 分钟；用可路由模型 `gpt-5.6-sol` 发边车形状请求；每步后读 Redis）：

| 请求 | `rateLimit:MRRLS:1` 长度 | 总桶 `rateLimit:1` tokens | SW 列表 `rateLimit:SW:user:1:v2` |
|---|---|---|---|
| 基线（已清空三个键） | 0 | 不存在 | 0 |
| A：通道 D 原生 `/v1/search`（HTTP 200） | 0（不变） | 不存在（未建桶） | 1（+1） |
| B：边车形状但 `tool_choice` 不匹配（HTTP 400） | 0（不变） | 540（建桶，扣 60） | 1 |
| C：边车形状正确（HTTP 200） | 1（+1） | 490（+10 补充 − 60） | 1 |

令牌桶参数与扣减额吻合：容量 `Count×duration = 10×60 = 600`，每次请求 `Requested = duration = 60`，速率 `Count = 10/s`。B 使桶从 600 扣到 540；C 在 1 秒后发生，先补 10 再扣 60 得 490。`rateLimit:MRRLS:1` 的列表条目时间戳为 `2026-12-19T21:01:38.596Z`（C 的落账时刻）。

结论：

1. **通道 D 原生搜索不消耗模型请求配额**——`/v1/search` 路由（`router/search-router.go`）不挂 `ModelRequestRateLimit`，走自己的 `SearchEndpointRateLimit`（mark `SW`）：A 后 MRRL 总桶连键都没创建，SW 列表从 0 变 1。
2. **`MRRLS` 成功计数只对 2xx 增加**：B（400）后仍为 0，C（200）后变 1。
3. **总请求令牌桶对所有 `/v1/messages` 请求计数**（含失败的 400）：B 与 C 都从总桶扣了 60。即「失败请求不占成功配额，但占总请求配额」。

此前这条口径只写在代码注释里，本轮用真实请求与 Redis 键复核后记入本 CR。**未改动任何限流代码**。

第一次尝试用 `claude-sonnet-5-5` 发边车请求得到 503 `model_not_found`——该模型在隔离副本无可用渠道（阶段 5 CR 同一边界），与限流无关；换隔离环境真实可路由的 `gpt-5.6-sol` 后走通（边车判定只看请求形状，不看模型名）。

## 观测二：反爬挑战页可达性（环境边界，非缺陷）

`service/search/fetch.go` 的挑战页识别（`fetchChallengeRe`：captcha / just a moment / checking your browser / 安全验证 / 人机验证 / 验证码 等，200 + 近空正文 + 命中挑战文案 → 判失败而非返回垃圾正文）只有单元测试覆盖。

本轮尝试在本环境真实触达一个挑战页作为实测证据，尝试过的候选约 20 个（taobao、suning、tieba、zhihu、12306、jd、douban、csdn、sina、nowsecure、cloudflare 等）均未触达——要么正常返回、要么被出口层拦截，**没有取到任何挑战页样本**。因此：

- 挑战页识别路径**仍是仅单元测试覆盖**，没有真实样本佐证；
- 已实测的相邻结论是：vimeo 的 403 挑战页与 reddit 的 403 Blocked 属于「上游直接拒绝」，走的是平台级 `site:` 回落，不是 fetch 内核的挑战页识别分支；
- 本条按环境边界记录，不声称已验证。

## 遗留缺口：classic 主题无搜索设置页（已在 PR #33 补齐）

**事实**（读代码与读生产状态核实）：

- 正式环境前端主题为 `classic`：`GET /api/status` 返回 `theme = classic`（`controller/misc.go` 取 `system_setting.ThemeSettingsSnapshot().Frontend`）；代码默认同样为 `classic`（`setting/system_setting/theme.go` 的 `Frontend: "classic"`）。
- 搜索设置页原本只存在于 `web/default`：`web/default/src/features/system-settings/models/search-settings.tsx`（455 行）与 `search-engine-tools.tsx`（385 行），经 `section-registry.tsx` 的 `search` 分区注册。
- 补齐前 `web/classic` 全仓零命中 `search_setting` / `SearchSetting`（`grep -rn` 计 0 条），classic 设置页装配清单 `web/classic/src/components/settings/OperationSetting.jsx` 里也没有对应条目。

**后果**：补齐前正式环境主题下的管理员没有任何界面可以配置内置搜索——总开关、29 后端与 provider_order、10 个平台、视频搜索开关、抓取策略、引擎测试与 SearXNG 探测都只能走 `PUT /api/option/` 的 JSON 接口手工写。这是可用性缺口，不是功能缺失（后端接口与 classic 的通用 option API 都在）。

**补齐情况**：已在 **PR #33**（`feat/classic-search-settings` → `dev`，提交 `342d838f1`）补齐，只动前端、不动后端：

- `web/classic/src/helpers/searchSettings.js`：`search_setting.*` 的取值解析、序列化与差异计算。列表字段按序列化后的线上格式比较，`'bing, ddg'` 与 `'["bing","ddg"]'` 视为同一个值，避免把无关键写进库。
- `web/classic/src/pages/Setting/Operation/SettingsSearch.jsx`：功能开关、后端与回退链、请求参数与计费、抓取策略、后端 JSON 五组；控件沿用 classic 既有 Semi Design 模式。
- `web/classic/src/pages/Setting/Operation/SearchEngineDiagnostics.jsx`：引擎测试、失败引擎一键写入 `disabled_providers`、engines 手册、SearXNG 实例探测与设为首选。`providers` 不是合法 JSON 对象时拒绝写入，不覆盖既有配置。
- 新增 94 条文案，7 个语言文件全部补齐（fr/ru/vi 为实际翻译）。

**门禁与实测**：classic 的 `bun test`（270 通过）、`bun run test:node`（192 通过）、`bun run lint`、`bun run build`、`bun run i18n:coverage`、`bun run i18n:complete`、`bun run i18n:lint` 全部退出码 0；浏览器实测（隔离环境 3001 + classic dev 5180）页面渲染无控制台错误，`max_results` 8 → 11 → 8 保存回环生效，引擎测试返回 searxng ok，SearXNG 探测可达 200，engines 手册可读。

**本 PR（后端 P3 收尾）不包含 classic 前端改动**；两者互不依赖（`/api/option/search/{test,probe}`、`/api/option/search/manual` 在 `origin/dev` 上已存在）。


## 验证

Go 1.27.5 工具链，本机 worktree：

```
gofmt -l service/search/                     # 无输出
go vet ./service/search/                     # 退出 0
go test ./service/search/ -count=1           # ok
go test -p 4 ./service/search ./controller ./setting/operation_setting -count=1   # 三包全 ok
```

隔离环境（`deploy/compose/dev-isolated.yml`，容器 `new-api-dev-isolated-new-api-1`）：

- 镜像用 `scripts/build-docker-local.sh new-api-local:dev` 重建（`HTTPS_PROXY=http://host.docker.internal:7890`），容器 `/new-api --build-info` 的 commit 与 HEAD 一致（`bf624a63a` 之后的 `-dirty` 来自未提交改动）。
- 三平台实时联调：reddit / vimeo / youtube 均 HTTP 200、5 条结果、note 如上。
- 收尾核对：恢复基线后 `POST /v1/search` 返回 **404**（总开关关闭），`search_setting.enabled=false`、`enable_search_api=false`、`platforms=[]`、`providers` 只剩 searxng local；MRRL 的 `rateLimit:MRRLS:1` 与 `rateLimit:1` 与 SW 键均已清理。
- 凭据卫生：本轮建的临时令牌共 5 个（`search-p3-verify-20261219` / `20261220` / `baseline-check` ×2 / `mrrl-observe`，id 154-158）全部软删并在库内核对 `deleted_at` 非空；本地令牌文件（mode 600）已删除；容器 `/etc/hosts` 里为绕开宿主 fake-IP DNS 而注入的真实 IP 已清理。生产数据库只读查询，未做任何写入。

## 未覆盖边界

- **classic 主题的搜索设置界面已在 PR #33 补齐**（见上节）——本 PR 不含该改动。
- **反爬挑战页识别没有真实样本**（见上节）——仅单元测试覆盖。
- **reddit/vimeo 的匿名上游端点对本部署出口不可用**是外部事实，回落是缓解不是修复；上游恢复后回落分支自然不再触发（回落只在「上游错误或空结果」时进入）。
- **平台级回落的可用性取决于网关回退链**：若管理员把 `provider` 与 `provider_order` 配成不可用组合，reddit/vimeo 回落也会失败，此时返回上游错误（不伪造空结果）。
- 本轮未做真实 Claude Code 客户端的边车全链路（与阶段 5 同一边界）；MRRL 观测用的是同形状 HTTP 请求，不是真实客户端。
- 29 后端未逐个持真实付费 key 联调（与阶段 5 同一边界）；本轮真实上游只覆盖 bing/ddg 视频源与 10 个平台的公开端点。

## 后续

- 本 CR 记录后不自动升级生产；生产发布需用户明确授权并按 `docs/operations/release-process.md` 执行。
- 提交本 PR 前在两个前端各跑一次 `format:check`（`web/default` 的 CI 门禁除 lint/typecheck/build 外还跑 prettier），本地只跑 lint 三件套会漏。
- classic 搜索设置页已在 PR #33 补齐（只动前端，不动后端）；PR #33 合并前需与本 PR 一并过 CI 门禁。
