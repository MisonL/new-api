# CR：内置搜索阶段 1b 交付记录（通道 D + advance_fetch 全量 + 平台/视频/手册/引擎测试）

日期：2026-12-18
分支：`feat/ai-tools-search`（worktree `/Volumes/GLOWAY/code/new-api/ai-tools-search`）
依据：`docs/architecture/ai-tools-search-support-plan-v2.md` §3.3/§3.9.8/§3.9.9/§3.9.10，
验收清单第 25-28、35-36、38 条。

## 交付与提交

| 提交 | 内容 |
| --- | --- |
| `fdcd08f17` | 首批 API 型后端 8 个（ddg/ddg_lite/anysearch/exa/tavily/keenable/firecrawl/parallel）+ MCP 助手 + 契约测试 |
| `d0a0488f9` | 平台搜索 10 个 + 视频搜索（Bing/DDG Videos）+ 契约测试 |
| `724e29e25` | 手册（5 静态主题 + 工具栏组合 + 管理端 engines）、引擎测试执行器、SearXNG 实例探测 |
| `2df0e9c83` | 通道 D `/v1/search*` 五端点 + 管理端 `/api/option/search/{test,probe,manual}` + SW 独立限流 + 路由 |
| `3c9f6db7f` | 补总开关门控（`search_setting.enabled`）与 engine 白名单 400 分类（哨兵 `ErrEngineNotAllowed`） |

抓取内核与 SSRF 边界此前已交付（`3535174b4`、`90e277d57`）。至此阶段 1b
全部验收项（25-28、35-36、38）由 httptest 契约测试覆盖。

## 验证记录

```text
go vet ./controller/ ./router/ ./middleware/ ./service/search/ ./relay/common/   退出码 0
go test ./controller/ -count=1 -timeout 550s            ok（18.6s，全包）
go test ./service/search/ -count=1                       ok
go test ./router/ ./middleware/ ./relay/common/ \
        ./common/ ./setting/operation_setting/ -count=1  ok
go build -p 4 ./...                                      通过（仅 web/classic/dist
                                                         embed 缺前端产物，本 worktree
                                                         未构建前端，与 Go 代码无关）
```

## 过程中发现并修复的缺陷（单测红→绿闭环）

1. **parallel 会话 id 负索引 panic**：LCG 乘法溢出后 `seed` 为负，负数 `%16`
   作为字符串下标直接 panic。改 crypto/rand 生成 32 位 hex；任何失败显式
   panic 而非时间回退。
2. **anysearch 401 匿名重试死分支**：`doBackendRequest` 对 4xx 返回
   `*ProviderError` 而非响应对象，原实现检查 `response.Status` 永远不命中。
   改为从错误路径识别 401/403；且 sticky 忽略期间持续输出 `Note`，不静默
   降级到匿名档。
3. **`SearchVideos` 错误链丢失**：`fmt.Errorf("%s")` 包装让上层
   `errors.As(*ProviderError)` 拿不到类别，改 `%w`。
4. **通道 D 缺总开关**：只查了 `enable_search_api`，漏了
   `search_setting.enabled`（方案 §3.3「总开关优先」）。
5. **engine 白名单违规被当 502**：`validateExplicitEngine` 错误进入统一
   502 路径；新增哨兵 `ErrEngineNotAllowed`，controller 转 400；multi 显式
   engines 补同样的白名单校验（原先只去重与过滤禁用）。
6. **stackoverflow 格式串误拼**：`"%.200s"+msg` 是字符串拼接而非格式化，
   上游错误原文可能整段进入文案且无截断。
7. **平台请求测试可达性**：平台/视频请求未显式标记时固定禁私网（不读全局
   开关）；单测通过 ctx 显式标记 + `allowAllPorts` 命中回环。这是测试
   注入点，生产路径不受影响。

## 有意的偏离（与 dsh 原实现）

- 平台/视频文案按本仓 ASCII 约定：星数 `stars: N`、回答状态 `answered/
  unanswered`（dsh 用 ⭐/✓）；`·` 分隔符保留（方案文本自带）。
- 不移植 dsh 的按平台代理出口表（wikipedia/v2ex/reddit 走代理是 dsh 部署
  环境约束）；网关平台请求一律直连，可达性由管理员评估（方案 §3.9.12）。
- vimeo 空结果回落走网关自己的回退链（`SearchWithChain`），不是插件工具层
  的默认 provider。

## 保留项

- 平台 API 与 Bing/DDG Videos 的线上可达性、反爬与字段结构：本机 2026-12-17
  仅核实 dsh 源码；阶段 2 起从目标出口复测（方案 §6 第 20 条）。
- 付费 15 个与模型内置 4 个后端适配器在阶段 5，契约测试同批补。
- 真机 curl 验收（SearXNG 8888、`/v1/search` 端到端计费与消费日志）留待
  隔离开发环境联调；本轮全部为 httptest 回环与内存 sqlite 验证。
- `docs/operations/search-backend.md` 在阶段 5 与文档任务一并落地（手册
  主题文本的 Go 常量届时作为校对基准）。
