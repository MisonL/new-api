# 首页数据加载性能优化（2026-12-24）

## 范围

用户要求「web 首页的数据加载性能再优化一下，新旧前端都要」，经确认拆成两批、分别提交：

- 第一批：首屏请求路径（低风险，6 个提交）。
- 第二批：两前端语言包按需加载（需重新构建两前端并核对产物）。

只动 `web/default`（Rsbuild + React 19）、`web/classic`（Vite + Semi Design）与 `web/tests` 的接线契约测试；未改后端接口、计费与鉴权链路。本轮未部署生产、未 push，dev 领先 `origin/dev` 48 个提交。

## 结论

| 批次 | 提交 | 效果 |
| --- | --- | --- |
| 首屏请求路径 | `a84581a41` | classic 与 default 首访不再等待首页内容接口，首帧不被 `/api/home_page_content` 阻塞 |
| 首屏请求路径 | `2e1aae38b` | default 顶栏品牌配置持久化 `loaded` 状态，回访不再先出品牌骨架 |
| 首屏请求路径 | `1abe87f67` | default 根路由不再 `await /api/setup`，路由解析链少一次串行等待 |
| 首屏请求路径 | `3bdc7b5f3` | classic 首页预取的公告直接交给弹窗，同一份公告不再请求两次 `/api/notice` |
| 首屏请求路径 | `dff9bf8f0` | default 系统配置持久化不依赖模块加载顺序（修掉 `bun test` 同进程下暴露的持久化存储不可用缺陷） |
| 首屏请求路径 | `b28eb3f39` | default 首屏系统配置复用同一次 `/api/status`，首屏该接口由 2 次降为 1 次 |
| 语言包按需加载 | `365dfbca4` | classic 首屏关键 JS gz 1,851,919 降到 1,010,091（-45.5%），入口 gz 975,995 降到 134,167（-86.2%）；default 入口不再打包 5 个非兜底语言包 |
| 格式修正 | `b457ff750` | 补 `a84581a41` 漏跑的 `format:check`，两前端 CI 格式门禁恢复可通过 |
| 复核修复 | `4b72d16ae` | classic 带地区后缀的语言码（`en-US`）也能取到按需语言包 |
| 复核修复 | `44c01860a` | default 完成初始化后不再被旧的 `['status']` 缓存弹回 `/setup` |

## 测量口径

三条口径写清楚，避免同名数字互相不可比：

- 首屏关键 JS：`dist/index.html` 中 `src`/`href` 直接引用的 `.js` 文件集合，classic 19 个、default 5 个；压缩后大小用 `node` 的 `zlib.gzipSync`（默认级别）逐文件计算后求和。
- 改动前的 classic 数字取自现网隔离容器 `http://127.0.0.1:3001` 内运行的改动前产物，用同一脚本抓取（`/tmp/measure-critical.cjs`，2026-12-24 17:00 前后采样）。改动前的 default 产物未保留，因此只报告移出了什么，不报改动前的合计体积。
- 语言文件体积：`src/i18n/locales/*.json` 的 gzip 大小；异步语言 chunk 体积按构建产物实际文件的 `zlib.gzipSync` 大小，两者不同（打包成对象字面量后压缩率有差异）。

| 项目 | raw | gz |
| --- | --- | --- |
| classic 关键 JS 改动前（19 文件，容器实测） | 6,389,750 | 1,851,919 |
| classic 关键 JS 改动后（19 文件） | 3,584,384 | 1,010,091 |
| classic 入口脚本改动前 `assets/index-BMjscIoP.js` | 3,329,067 | 975,995 |
| classic 入口脚本改动后 `assets/index-DKlzlDNm.js` | 523,701 | 134,167 |
| default 关键 JS 改动后（5 文件） | 2,464,382 | 664,334 |
| default 入口脚本改动后 `static/js/index.6b30e5f0f0.js` | 1,067,194 | 238,896 |

入口脚本语言探针：classic 改动前入口同时命中 zh-CN、zh-TW、ru、ja、fr、vi、en 七个标记，改动后只命中 zh-CN；default 改动后入口只命中 en，非兜底语言成为独立异步 chunk（zh 108,559 / fr 108,145 / ru 126,012 / ja 114,589 / vi 107,580 gz）；classic 异步语言 chunk 为 en 140,147 / fr 152,372 / ja 146,487 / ru 169,708 / vi 144,536 / zh-TW 120,090 gz。default 五个非兜底语言文件本身 gz 合计 572,638。

## 实现要点（语言包按需加载）

- 新增 `createLocaleLoader` 工厂，两前端各一份（classic 带 AGPL 头）：`ensure(lng)` 解析语言代码、同一语言并发请求共用一次动态 import、成功后 `addResources` 并记为已加载；失败经 `onError`（console.error）上报且不记为已加载，下次切换会重试，不静默降级。
- 入口只静态 import 兜底语言（classic `zh-CN`、default `en`），其余语言用 `import('./locales/<code>.json')` 动态取回。
- 为覆盖站点里十余处 `i18n.changeLanguage` 调用点，把 `i18n.changeLanguage` 改写为「先 `ensureLocale(lng)` 再调原实现」，调用方无需改动。
- 入口渲染前 `await localeReady`（初始化后再确保当前语言已加载），避免首帧先闪兜底语言。

## 门禁与验证

两前端均按 `.github/workflows/repo-gates.yml` 的同源命令在本地重跑（退出码均为 0）：

| 前端 | 命令 | 结果 |
| --- | --- | --- |
| classic | `bun run lint`（prettier --check + eslint） | 0；修掉 2 条 unused eslint-disable 后全仓通过 |
| classic | `bun test` | 0（290 用例 0 失败） |
| classic | `bun run test:node` | 0（含 `web/tests/localeLazyLoading.test.mjs` 2 通过） |
| classic | `bun run build` | 0（5m18s，Safari 兼容检查通过） |
| classic | `node ../scripts/i18nCoverageGate.mjs` | 0（7 个语言文件覆盖全部键） |
| classic | `node ../scripts/i18nLintGate.mjs` | 0（未超出基线） |
| 两前端 | `node scripts/i18nTranslationCompletenessGate.mjs`（在 `web` 下） | 0 |
| default | `bun run lint` | 0 |
| default | `bun run format:check` | 0（修 `b457ff750` 前为 1，报 `home/index.tsx` 与 `home/types.ts`） |
| default | `bun run typecheck` | 0 |
| default | `bun test` | 0（367 用例 0 失败） |
| default | `bun run build` | 0（Safari 兼容改写 3 个文件，检查通过） |
| default | `node ../scripts/i18nDefaultCoverageGate.mjs` | 0（4325 字面量键 × 6 语言文件） |

反向验证（证明测试不是摆设）：

- 给 classic `i18n.js` 临时加回 `import enTranslation from './locales/en.json'`，`node --test web/tests/localeLazyLoading.test.mjs` 退出码 1（✖ classic 语言包按需加载）；还原后退出码 0。
- 删掉 default `locale-loaders.ts` 里的 `loaded.add(code)`，`bun test src/i18n/locale-loaders.test.ts` 退出码 1，红的是去重用例与失败重试用例两条；改坏 `extractTranslationBundle` 的嵌套解包后解包用例转红；还原后 4 通过。
- 首次反向验证的替换串多写了一个分号（文件经 prettier 后无分号），实际未生效，已按 grep 计数确认变异生效后重做，以上为生效结果。

## 真实浏览器验收

在隔离的临时静态服务器（classic dist 127.0.0.1:4178、default dist 127.0.0.1:4179，`/api` 代理到 127.0.0.1:3001）上用 ego-browser 实测：

- classic 首访：FCP 1508ms，20 个 JS，传输 1,026,879 字节，`window.__i18n.language` 为 zh-CN，未请求任何语言 chunk，标题「统一的 大模型接口网关」渲染正常，0 控制台错误。
- default 首访：FCP 3332ms，10 个 JS，传输 858,765 字节，按浏览器语言动态取回 zh chunk 渲染中文；顶栏切到 Français 只新增 1 个 chunk（`1r.48d7294351.js`）且界面转法语，切回中文正常；刷新后 0 控制台错误。
- 临时服务器与 ego-browser 任务空间已关闭，端口 4178/4179 已确认无监听。

## 复核（同日第二轮）

对上述提交逐处复核，发现两条并修掉：

| 编号 | 问题 | 影响 | 修复 |
| --- | --- | --- | --- |
| R2-1 | default 完成初始化后仍被弹回 `/setup` | 根组件读的是缓存的 `['status']`——那是向导完成前取的（`setup:false`，5 分钟内算新鲜）：向导成功 → `navigate('/')` → 根组件按旧缓存 replace 回 `/setup` → `/setup` 的 beforeLoad 按最新状态又 `redirect('/')`，来回弹跳直到缓存过期或用户手动刷新。改动前根路由 beforeLoad 每次现取 `/api/setup`，没有这个问题 | 新增 `markSetupCompletedInStatusCache`（把 `['status']` 缓存置 `setup:true` 并 invalidate 触发后台刷新），在向导成功回调、向导查到已初始化的分支、`/setup` 路由 beforeLoad 三处调用 |
| R2-2 | classic 显式切到带地区后缀的语言时不预取语言包 | 改动前七种语言静态打包，`changeLanguage('en-US')` 经 i18next `currentOnly` 解析成 `en` 就能显示英文；改动后 `ensureLocale('en-US')` 归一化仍是 `en-US`，没有这个语言包 → 不加载 → 切过去只剩兜底中文 | 新增 `resolveLocaleBundleCode`：归一化后没有对应语言包时退回基础语言（`en-US` → `en`），兜底语言与未知语言返回不加载 |

复核轮的测试与门禁：

- `web/default/src/features/setup/setup-redirect.test.ts` 加两条（补丁保留其它字段并使 `shouldRedirectToSetup` 变 false；缓存为空时不凭空写数据）：3 通过 exit 0；反向验证删掉 `setQueryData` 补丁后目标用例转红（exit 1，2 通过 1 失败），还原后 exit 0。
- `web/classic/src/i18n/language.test.js` 新增 3 条：`bun test src/i18n/` 6 通过 exit 0；反向验证去掉「退回基础语言」后第 2 条转红（exit 1），还原后 exit 0。
- classic 修复后全量重跑：`bun run lint` 0、`bun test` 0、`bun run test:node` 0、`bun run build` 0（9m14s，Safari 兼容检查通过）。重建后首屏关键 JS raw 3,584,494 / gz 1,010,133（入口 `assets/index-Uudw7e_R.js` raw 523,811），比修复前的 3,584,384 / 1,010,091 只多这个解析函数本身。
- default 修复后全量重跑：`bun run typecheck` 0、`bun test` 0（369 用例，比修复前多 2 条）、`bun run format:check` 0、`bun run lint` 0、`bun run build` 0（Safari 兼容检查通过）。重建后首屏关键 JS raw 2,464,624 / gz 664,414（入口 `static/js/index.7c41e56670.js` gz 238,977，只含 en），修复前为 2,464,382 / 664,334。
- 端到端验收（default 修复）：用当前源码编一份 throwaway 二进制（内嵌刚构建的两个 dist，`-X common.Version` 对齐 dist 的 release 元数据），SQLite 与日志都落在 `/tmp/na-setup/run`，`NEW_API_SKIP_DOTENV=true`、独立 `SESSION_SECRET`/`CRYPTO_SECRET`、端口 3009，未碰 dev 容器与生产；因为主题选项 `theme.frontend` 默认 classic，先跑一次建库再写入 `theme.frontend=default` 后重启，`GET /` 确认返回 default 产物。
  - 未初始化实例访问 `/`：5 秒后 URL 为 `/setup`（去掉 beforeLoad 之后重定向仍生效），服务端 `GET /api/setup?t=...` 两次（页面加载与路由跳转各一次）。
  - 走完向导提交：`POST /api/setup` 200（20:13:59）→ 紧接着两次 `GET /api/status`（`invalidateQueries` 触发的后台刷新）→ 服务端 `/api/status` 返回 `setup:true`，users 表出现 root（role 100）。
  - 提交后 14 秒内每 700ms 采一次 URL，20 次全部停在 `/`，没有出现 `/setup` 与 `/` 来回弹跳。
  - 现场已收：进程由我启动并 kill（3009 已确认无监听），`/tmp/na-setup` 已删除，ego-browser 任务空间已 finish。
- 未做：修复前的反向端到端复现（需要另建 worktree 重新构建 dist 与二进制两遍）。本轮的「修复前会弹跳」依据是代码路径与单元级反向验证（删掉缓存补丁后 `shouldRedirectToSetup` 仍为 true，用例转红）。

## 遗留与建议

- classic 首屏仍 `modulepreload` 了 `markdown-core`（gz 189,085、raw 626,359，含 marked/katex/highlight 相关），因为 `marked` 被 `pages/Home`、`layout/NoticeModal`、`pages/About`、dashboard 面板静态导入；多数部署没有自定义首页与公告。把这些调用点改成解析时动态导入，可再砍掉这一份首屏体积。本轮未做。
  - 2026-12-25 归因更正（按 `0a348d5db`/`98bb8045c` 工作树的 `dist` 实测）：这条把
    承载包写错了。`marked` 不在 `markdown-core` 里，它按 `vite.config.js:225` 归到
    `tools` 分块（`tools-*.js` raw 113,181，与 `axios`、`history` 同组），且
    `tools-*.js` 本身也在首屏 preload 列表里。`markdown-core-*.js`（raw 626,359）里是
    `react-markdown` 与 `katex`（该文件内 `react-markdown` 命中 1、`katex` 命中 4）。
    入口把它拉进来的直接证据：`index-*.js` 里有一条
    `import{R as wr}from"./markdown-core-CROwRlKh.js"`，而 `R` 即该块内的
    `L0=sr(((e,t)=>{t.exports=z0()}))`，`z0` 的函数体是
    `Symbol.for("react.transitional.element")` 构造 element —— 也就是
    **React JSX runtime 的 CJS 垫片被 `manualChunks` 归进了 `markdown-core`**，于是
    入口对这块产生静态依赖，整块 626 KB 进了首屏，而不是因为首页用了 marked。
  - 因此「把 marked 改成动态导入」并不能砍掉这块：marked 与 `axios` 同组，拆它只影响
    `tools`。
  - 2026-12-26 收口（在 `49011eeb3` 的隔离工作树上做分块试验，构建命令
    `vite build`，另跑 `--minify false --sourcemap` 读模块归属）：这块**不是分块配置能
    摘掉的**，入口和 `semi-ui` 对 `markdown-core` 的依赖来自 Semi 本体。
    1. 首屏基线：`dist/index.html` preload 22 个文件，JS gz 874,539 + CSS gz 168,521
       = 1,043,060 字节；其中 `markdown-core-*.js` raw 626,410 / gz 187,431，
       `semi-ui-*.js` raw 1,803,763 / gz 488,774。
    2. 依赖符号（非压缩构建可直接读名字）：`index-*.js` 只从 `markdown-core` 取
       1 个 —— `require_jsx_runtime`；`semi-ui-*.js` 取 9 个 —— `VFile`、
       `stringifyPosition`、`require_jsx_runtime`、`remarkRehype`、
       `name`（`estree-util-is-identifier-name`）、`visit`、`remarkGfm`、`unified`、
       `remarkParse`。入口那条 `import{R as wr}` 就是 jsx-runtime 的 CJS 垫片，
       此前判断成立。
    3. 上游成因：`@douyinfe/semi-foundation/lib/es/markdownRender/foundation.js`
       静态 `import '@mdx-js/mdx'`，把整条 unified/micromark 工具链接进 Semi；
       classic 有 323 处 `from '@douyinfe/semi-ui'` 的 barrel 导入，所以这条工具链
       随 `semi-ui` 进入初始块，并与 `react-markdown` 共用同一批底层模块。
    4. 分块试验结果：给 jsx-runtime 显式点名 `react-core`、把 unified 生态整体划到
       `markdown-utils` 之后，`markdown-core` 降到 raw 589,027 / gz 177,042，新增
       `markdown-utils` raw 353,036 / gz 103,700，首屏总量 1,042,768 字节 —— 与基线
       差 292 字节（等于没变），因为 `markdown-core` 仍在 preload 列表里：
       `markdown-utils` 反过来要从 `markdown-core` 取 35 个符号。
    5. 为什么改了规则没用：非压缩产物里的模块注释显示
       `node_modules/vfile/lib/index.js`、`node_modules/unified/lib/index.js`、
       `node_modules/mdast-util-to-hast/lib/index.js`、
       `node_modules/react/jsx-runtime.js` 物理落在 `markdown-core-*.js` 内，
       尽管 `manualChunks` 已把它们显式指向别的块；换成 rolldown 原生的
       `output.advancedChunks.groups`（带 `priority`）仍然落回同一块。
       即 vite 8.3.7 / rolldown 1.2.19 对这些按 CJS 解析的模块不按分块名放置。
    6. 下一步（未做，需单独评审）：要真正砍掉这块，得切断 Semi barrel 对
       `markdownRender` 的静态依赖 —— 改按组件路径导入
       （`@douyinfe/semi-ui/lib/es/...`）或对 `markdownRender` 的 `@mdx-js/mdx`
       做 alias 排除。这是跨数百个文件的改动，且 classic 的构建链不校验未定义标识符，
       必须逐路由用真实浏览器验收，不适合夹在性能收尾里做。
  - 复核分块归属的方法：看非压缩产物里的 `// node_modules/...` 模块注释落在哪个
    chunk，不要只看块名是否存在；`manualChunks` 里的 `console.log` 不会进构建日志，
    要落盘观察用 `fs.appendFileSync`。
- classic 首屏最大的剩余项是 `semi-ui`（gz 492,793），属组件库本体，收益要等按路由拆分入口才谈得上。

## 边界与未覆盖

- 现网容器对静态资源启用 gzip（`router/web-router.go:62` 的 gin-contrib/gzip；探针 `curl -H 'Accept-Encoding: gzip'` 返回 `Content-Encoding: gzip`、`Vary: Accept-Encoding`，旧入口实测传输 1,009,792 字节）。本文的 gz 数字是 `zlib.gzipSync` 默认级别（与 gin 的 `DefaultCompression` 同级别），对新旧两侧用同一算法，可近似当作传输量。本节此前写作「容器不压缩静态 JS」，来源是一次 `curl -sI`（HEAD）探测——HEAD 不返回该头，判断有误，已在 2026-12-24 的更正提交里改写；`365dfbca4` 的提交信息里同样这句话是错的，历史记录不改。
- classic 切换语言后会被 `PageLayout` 的用户偏好回弹逻辑改回原语言；改动前（旧构建）同样如此，属既有行为，本轮未改，已确认语言包本身能加载且译文可取到。
- 临时静态服务器的 `/api` 代理对 `/api/notice`、`/api/home_page_content` 有约 6 秒额外延迟（直连 3001 为 74ms），属代理脚本问题，不是产品缺陷。
- 浏览器 FCP 数字受本机负载与冷缓存影响，只用于确认「不阻塞、不闪、无报错」，不作为前后对比指标；体积对比以产物字节为准。
- 未做生产部署、未 push、未动其他会话的未跟踪文件（`docs/superpowers/...`）。
