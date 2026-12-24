# 首页数据加载性能优化（2026-12-24）

## 范围

用户要求「web 首页的数据加载性能再优化一下，新旧前端都要」，经确认拆成两批、分别提交：

- 第一批：首屏请求路径（低风险，6 个提交）。
- 第二批：两前端语言包按需加载（需重新构建两前端并核对产物）。

只动 `web/default`（Rsbuild + React 19）、`web/classic`（Vite + Semi Design）与 `web/tests` 的接线契约测试；未改后端接口、计费与鉴权链路。本轮未部署生产、未 push，dev 领先 `origin/dev` 45 个提交。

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

## 边界与未覆盖

- 现网容器对静态 JS 不做压缩（响应无 `Content-Encoding`，`assets/index-BMjscIoP.js` 以 3,329,067 原始字节下发）；本次减少的是原始体积，开启 gzip/br 是另一项独立改动，本轮未做。
- classic 切换语言后会被 `PageLayout` 的用户偏好回弹逻辑改回原语言；改动前（旧构建）同样如此，属既有行为，本轮未改，已确认语言包本身能加载且译文可取到。
- 临时静态服务器的 `/api` 代理对 `/api/notice`、`/api/home_page_content` 有约 6 秒额外延迟（直连 3001 为 74ms），属代理脚本问题，不是产品缺陷。
- 浏览器 FCP 数字受本机负载与冷缓存影响，只用于确认「不阻塞、不闪、无报错」，不作为前后对比指标；体积对比以产物字节为准。
- 未做生产部署、未 push、未动其他会话的未跟踪文件（`docs/superpowers/...`）。
