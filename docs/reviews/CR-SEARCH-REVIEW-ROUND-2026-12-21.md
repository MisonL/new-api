# 内置搜索与 classic 设置页：补评回合与修复收口（2026-12-21）

## 范围

PR #32（搜索 P3 收尾）、#33（classic 搜索设置页）、#34（边车 P3）、#41（dsh 边车形态）合并后缺少独立评审覆盖，本回合补做。两路独立评审各自读完整 diff、改动前后函数与调用方，并实际运行测试：

- 后端：`service/search/` 八个文件与 `relay/claude_search_sidecar.go`。
- 前端：`web/classic/` 四个文件与 7 个语言文件。

问题仍按 P0-P3 分级；修复后由原评审者复评，直到清零。

## 结论

| 轮次 | 后端 | 前端 |
| --- | --- | --- |
| 初评 | P0 0 / P1 0 / P2 0 / P3 6 | P0 0 / P1 1 / P2 3 / P3 8 |
| 复评 | 新发现 P1 1（`stripQueryEcho` 越界 panic），修复后复核通过 | 新发现 P2 1（loading+disabled 吞加载态）、P3 1（错误文案优先级回退），修复后复核通过 |

最终 P0/P1/P2/P3 全部清零；P3-2、P3-5、P3-7 的处置与取舍见下。

## 修复清单

后端：

| 编号 | 问题 | 修复 |
| --- | --- | --- |
| P3-1 | `RESOURCE_EXHAUSTED` 不在信号表，Gemini 200 正文配额错误归 unknown | `quotaSignals` 增加 `resource exhausted`，分类用例覆盖 |
| P3-2 | 200 正文按文本命中可触发进程级永久冷却；`message` 可能回显用户查询 | 分类前用 `stripQueryEcho` 剥离回显查询 |
| P3-3 | vimeo/reddit 回落结果被 host 过滤为空时丢失回落 note | 过滤为空仍返回 `*FB` note，两条测试钉住 |
| P3-4 | 注释漂移：`videoGet` 注释重复、`SearchPlatform` 未提 reddit 回落 | 删重复、改注释 |
| P3-5 | 边车 400 文案含不可达分支（缺省 `tool_choice` 不命中消息时直接透传） | 按实际可达条件重写 |
| P3-6 | DDG `content` 回退只判前缀，URL 混说明文字时产出非法链接 | 拒绝空白内容，`url.Parse` 校验 Host |
| 新 P1 | `stripQueryEcho` 按 lower 文本字节偏移切原文，展开型小写（如 U+023A Ⱥ → U+2C65 ⱥ）越界 panic；multi 模式 goroutine 无 recover | 改为全程 rune 比较与切片；先红后绿（修复前实际 panic `slice bounds out of range [16:13]`），评审者另以 20 万组随机输入复验无 panic |

前端：

| 编号 | 问题 | 修复 |
| --- | --- | --- |
| P1-1 | 保存/诊断写入不检查 `success:false`，被拒配置提示成功 | 两处判 `success:false`；部分成功如实报「已保存 N 项，保存 X 失败」 |
| P2-1 | 「设为首选」在 `searxng_mode=custom/public` 写被忽略的字段 | 按模式分支：public 拒绝并提示、custom 写 `endpoints` 首位、local 写 `endpoint` |
| P2-2 | 诊断写入被表单旧草稿覆盖 | `onServerValueWritten` 用写入值替换该键草稿 |
| P2-3 | 引擎测试可并发，loading 互相清掉 | 单一 `testing` 守卫 + 按钮互斥禁用 |
| P3-1 | 首选后端 hint「留空等同 searxng」与后端校验冲突（空值被拒） | 删除该句 |
| P3-2 | `Form` 的无效 `values` prop | 删除，保留 `setValues` 同步 |
| P3-3 | 装饰字符 `checkedText='｜'`/`uncheckedText='〇'` | 删除 |
| P3-4 | 表格复选框无名称 | 加 `aria-label` |
| P3-5 | 组件接线无测试 | 抽 `applyDisableSelection` 并测试；新增 `web/tests/classicSearchDiagnosticsWiring.test.mjs` 源码契约测试钉住调用点，回退即变红 |
| P3-6 | 无已启用引擎时无任何反馈 | `showInfo` 并清空禁用选择 |
| P3-7 | 首次加载无条件覆盖，首拉失败恢复时丢已编辑字段 | 首加载与刷新统一走 `mergeSearchOptionValues` |
| P3-8 | 文本字段不 trim，保存后服务端值与本地区别反复提交 | 序列化文本 `trim()` |
| 新 P2 | `loading` 与 `disabled` 同时传，Semi 丢弃加载态，长时间测试无进度指示 | 承载 loading 的按钮不 disabled，重入靠守卫 |
| 新 P3 | 错误文案优先 `error.message`，axios 通用英文盖掉后端信息 | `response.data.message` 优先 |

## 取舍（rulings）

- P3-2 不把 200 正文的 quota/auth 降为短冷却：同形风险在 4xx 正文已存在；本次新增面是查询回显，已在分类前剥离；降级会让真实配额耗尽的 200 上游（如 Gemini `RESOURCE_EXHAUSTED`）在每个请求上重试。代价：上游自身文案含 `balance`/`credits` 且并非配额时，仍可能把后端锁到进程重启。
- P3-5 不引入 jsdom/testing-library：classic 测试栈是 `node:test`，无 DOM 环境；为一条 P3 引入整套组件测试依赖，收益低于维护成本。改用仓库已有的源码契约测试（`web/tests/` 下 `readFileSync` 扫源文，随 `bun run test:node` 执行）钉住组件调用 `applyDisableSelection`，反向验证：把调用改回展开对象后该测试在预期断言处变红，恢复后通过。代价：契约钉的是调用形态，不是真实事件行为。
- P3-7 原「Semi InputNumber 挂载把 0 夹到 min」的依据经复核在 2.104 不成立（挂载通知 `''`，序列化与空基线的 `'0'` 相同），因此首加载改走合并；加载完成前已输入的字段会保留而不是被覆盖。

## 验证

- 后端：`go test ./service/search ./relay ./setting/operation_setting -count=1` 全绿；按项目门禁另跑 `go test ./controller ./model ./relay/common ./relay/helper ./service -count=1` 全绿；`go build ./...` 退出 0；`gofmt -l`、`go vet` 无输出。
- 前端：`bun run lint`、`bun test`（281 pass）、`bun run test:node`（193 pass，含新增接线契约）、`bun run i18n:coverage`/`i18n:complete`/`i18n:lint`、`bun run build` 全绿。
- 反向验证：评审者用 `go test -overlay` 换入修复前文件，4 条后端新用例在预期断言处变红（含 panic 用例的 `slice bounds out of range [16:13]`）。
- 真实浏览器未在本回合重跑：classic 设置页的加载态与复选框名称按 Semi 2.104 源码行为核对。

## 未覆盖边界

- 真实上游行为（Bing 表单码、DDG v.js 字段、reddit/vimeo 现网 403）沿用此前实测，本回合未联网复验。
- 查询回显的 URL 编码或变形写法不剥离，仍可能残留信号词。
  （2026-12-31 部分收口 `07c95d25c`：整串 percent 与 `+` 两种编码形态、以及十六进制
  大小写差异已按折叠比较剥离；只做了**部分**编码的回显（空格原样、非 ASCII 转义或反之）
  仍不剥离——按单词逐个转义去匹配会连普通词一起删掉。见 `CR-DEV-BACKLOG-2026-12-31.md`。）
- classic 组件事件级测试缺口（见 P3-5 取舍）。
