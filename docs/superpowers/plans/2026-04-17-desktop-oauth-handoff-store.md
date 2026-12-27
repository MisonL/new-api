# Desktop OAuth Handoff Store Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让桌面端 OAuth handoff 状态支持 Redis 共享存储，使 Docker/K8s 多实例部署不依赖 sticky session。

**Architecture:** 将当前进程内 map 封装为 store 接口，并新增 Redis store。controller 只调用统一 store 函数，普通 Web OAuth 协议和前端 handoff API 保持不变。

**Tech Stack:** Go 1.25、Gin、go-redis/v8、项目统一 `common.Marshal` / `common.Unmarshal`。

---

## 文件结构

- Modify: `controller/oauth_desktop.go`
  - 保留 HTTP handler、常量、`desktopOAuthRequest` 类型和公开包装函数。
  - handler 不直接操作 map。
- Create: `controller/oauth_desktop_store.go`
  - 定义 store 接口、memory store、Redis store、store 选择逻辑。
- Modify: `controller/oauth_desktop_test.go`
  - 将原先直接重置 map 的测试改为重置 store。
  - 补充 store 行为测试。
- Modify: `.env.example`
  - 说明多实例桌面 OAuth handoff 必须启用 Redis。
- Modify: `AGENTS.md`
  - 增加桌面 OAuth handoff 多实例状态面规则。

### Task 1: Store 接口与 Memory Store

- [x] **Step 1: 写 failing test**

在 `controller/oauth_desktop_test.go` 增加测试，调用 `resetDesktopOAuthStoreForTest(newMemoryDesktopOAuthStore())` 后验证 create、complete、consume 行为。

- [x] **Step 2: 运行测试确认失败**

Run: `go test ./controller -run TestDesktopOAuthStoreLifecycle -count=1`

Expected: FAIL，原因是 store 接口与 reset helper 尚不存在。

- [x] **Step 3: 实现接口和 memory store**

在 `controller/oauth_desktop_store.go` 中实现：

```go
type desktopOAuthRequestStore interface {
	Create(request *desktopOAuthRequest) error
	GetByState(state string) (*desktopOAuthRequest, bool)
	GetByHandoff(handoffToken string) (*desktopOAuthRequest, bool)
	Complete(state string, resultUserID int) error
	Fail(state string, message string) error
	Consume(handoffToken string) (*desktopOAuthRequest, bool)
}
```

`memoryDesktopOAuthStore` 保留现有 map、mutex 和过期清理逻辑。

- [x] **Step 4: 运行测试确认通过**

Run: `go test ./controller -run TestDesktopOAuthStoreLifecycle -count=1`

Expected: PASS。

### Task 2: Controller 调用收敛

- [x] **Step 1: 修改包装函数**

`createDesktopOAuthRequest`、`getDesktopOAuthRequestByState`、`getDesktopOAuthRequestByHandoff`、`completeDesktopOAuthRequest`、`failDesktopOAuthRequest`、`consumeDesktopOAuthRequest` 均改为调用当前 store。

- [x] **Step 2: 保持错误显式**

`StartDesktopOAuth` 创建失败时返回 `common.ApiError`；callback 完成或失败写入失败时返回显式错误或日志，不制造假成功。

- [x] **Step 3: 运行现有桌面 OAuth 测试**

Run: `go test ./controller -run 'TestDesktopOAuth|TestHandleOAuthDesktop|TestHandleOAuthMarksDesktop' -count=1`

Expected: PASS。

### Task 3: Redis Store

- [x] **Step 1: 实现 Redis key 和 JSON 编解码**

在 `controller/oauth_desktop_store.go` 中新增 Redis store，使用：

- `new-api:desktop_oauth:v1:handoff:<handoff_token>`
- `new-api:desktop_oauth:v1:state:<state>`

编解码必须使用 `common.Marshal` 与 `common.Unmarshal`。

- [x] **Step 2: 实现原子消费**

`Consume` 使用 Redis Lua 同时读取主记录、删除主记录、删除 state 索引。

- [x] **Step 3: Store 自动选择**

当 `common.RedisEnabled && common.RDB != nil` 时使用 Redis；否则使用 memory。

- [x] **Step 4: 运行 controller 测试**

Run: `go test ./controller -run 'TestDesktopOAuth|TestHandleOAuthDesktop|TestHandleOAuthMarksDesktop' -count=1`

Expected: PASS。

### Task 4: 文档和环境说明

- [x] **Step 1: 更新 `.env.example`**

在 Redis 配置处说明：单实例可不启用 Redis；多实例或负载均衡部署桌面 OAuth handoff 必须启用 Redis。

- [x] **Step 2: 更新 `AGENTS.md`**

增加规则：桌面 OAuth handoff 多实例部署必须使用 Redis 共享状态，不允许依赖 sticky session 作为长期方案。

### Task 5: 分层验证

- [x] **Step 1: Controller 定向测试**

Run: `go test ./controller -run 'TestDesktopOAuth|TestHandleOAuthDesktop|TestHandleOAuthMarksDesktop' -count=1`

Expected: PASS。

- [x] **Step 2: 全量 Go 测试**

Run: `go test ./...`

Expected: PASS。

- [x] **Step 3: 前端桌面运行时测试**

Run: `bun test web/tests/desktopRuntime.test.mjs`

Expected: PASS。

- [x] **Step 4: Tauri Rust 测试**

Run: `cargo test --manifest-path desktop/tauri-app/src-tauri/Cargo.toml --test runtime_support --test window_bounds`

Expected: PASS。
