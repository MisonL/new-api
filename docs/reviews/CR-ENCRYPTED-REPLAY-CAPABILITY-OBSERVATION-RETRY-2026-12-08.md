# 加密推理回放能力观测与传输级重试（2026-12-08）

## 背景

上一轮定位 225 渠道在 gpt-6.1-sol 上的错误路由时确认了两件事：

- `strip_codex_encrypted_context` 是纯手动开关，没有任何流程会根据渠道实际能力自动判定；225 上的错误开启使全部 opaque 回放请求在预检阶段被跳过。
- 对上游的实测（真实 codex-cli 请求头 + 真实 encrypted_content + 篡改对照）证明：`encrypted_content` 是自包含密文，由 OpenAI 同一算力池在服务端解密，中转站只是转发字节；"接受请求"不等于"真的解密"（204 篡改后 400 为真校验，220/225 篡改后 200 为忽略）。

由此产生三项优化：能力判定可观测并可在失败后自动收敛、诊断信息可查、opaque 回放的跨渠道重试从"完全禁止"收窄为"仅传输级失败允许"。

## 变更

### dto：能力解析来源与观测字段族（57745bf43）

- `ResponsesChannelCapabilityRegistry` 新增 `EncryptedReplay *ResponsesEncryptedReplayObservation`（status/source/observed_at/expires_at/evidence_count/model/reason）。
- 新增 `DescribeResponsesEncryptedReasoningReplayCapability(channelType)`，解析优先级：strip 手动开关 > 手动 registry 布尔 > 新鲜且达阈值的 rejected 观测（证据数 >= 2，TTL 24h）> 上游 profile 默认 > 渠道类型默认。
- accepted 观测仅用于展示，永不改变路由。

### model：观测落库（94b6c6ee7）

- `MarkResponsesEncryptedReplayObservation`：cache 快路径；无变化不写库（accepted 每小时最多刷新一次，rejected 达到阈值后停止累加）；写路径用 `SELECT ... FOR UPDATE`（SQLite 除外）串行化并同步渠道缓存。
- `ClearResponsesEncryptedReplayObservation`：管理端恢复路径，清除观测后回到手动设置与 profile 默认。
- 渠道更新保存时保留既有 registry（表单未提交该字段时不清空）。

### controller：观测接线与诊断接口（50f2d693a）

- 失败侧：仅当 opaque 回放在真实请求（非渠道测试、非本地 strip-retry）上命中 "encrypted content" 语义的 4xx 拒绝时写入 rejected 证据；429、5xx 与通用 400 不计证据。
- 成功侧：写入 accepted 观测，仅展示。
- skip 计数：进程内 24 小时分桶，按渠道与原因聚合 Responses 路由预检跳过。
- 新接口：`GET /api/channel/:id/capability` 返回解析结果、来源、观测详情与 24h 跳过计数；`DELETE /api/channel/:id/capability/observation` 清除观测。

### relay：opaque 回放的传输级重试白名单（c438c924b）

- 原实现对所有 opaque 回放失败无条件禁止跨渠道重试。实测与语义分析表明：上游 502/503/504/524 或传输中断（响应体不可读）时请求没有在上游完成，密封推理状态未被消费，换渠道重放是安全的。
- 现在只有闭集白名单允许重试：`IsUpstreamTransportInterruptedError` 或状态码 502/503/504/524，且必须在共享请求级安全门禁（body 读取不安全、用量已结算、SSE 已写、确定性错误、亲和性）之后，并受重试预算与显式指定渠道约束；不落入通用状态码重试区间。
- 4xx 内容拒绝、429 限流与本地哨兵错误保持抑制并打 `suppressed_cross_channel` 标记，行为与原来一致。

### 前端（web/default）

- strip 开关的持久化与展示扩展到 Codex 渠道（类型 57）；文案改为"Exclude encrypted reasoning replay requests from this channel"，与后端实际行为（预检排除 + 1/3 类型的字面剥离）对齐。
- 编辑抽屉内新增只读诊断面板：显示解析后的能力、来源、观测详情、24h 跳过计数，并提供清除观测按钮。

## 不变量与边界

- accepted 观测永不改变路由；rejected 结论必须新鲜且累计证据达到阈值。
- 观测证据的排除面：渠道测试流量、本地 strip-and-retry 恢复请求。
- 与 `docs/reviews/archive/CR-RESPONSES-OPAQUE-REPLAY-INTEGRATION-2026-07-29.md` 中"opaque body 不跨渠道重试"的旧不变量相比，本次把该不变量收窄为"仅传输级失败可重试"，其余失败类型保持抑制。
- 诊断面板与接口返回的跳过计数来自进程内存（单实例），多实例部署时需分别查看。

## 验证

后端（工作区 /Volumes/Work/code/new-api，Go 1.27.4）：

- `go test ./controller/ -v -count=1 -run "TestIsResponsesEncryptedReplay|TestRecordResponsesEncryptedReplay|TestPreserveResponsesCapabilityRegistryOnUpdate|TestChannelCapabilityEndpoint|TestGetChannelCapabilityRejectsUnknownChannel|TestIsOpaqueEncryptedReplayRetryableTransportFailure|TestRelayRetriesOpaque|TestRelayDoesNotRetryOpaque|TestRelayRetriesResponsesAfterUnreadable|TestRelayDoesNotRetryUnreadable"`：退出码 0，13 项全部 PASS（含新增：传输中断必重试并换渠道成功、内容拒绝不重试、429 不重试、白名单分类、观测累积/排除、能力接口 GET/DELETE）。
- `go test ./controller ./model ./relay/common ./relay/helper ./service -count=1`：退出码 0，五个包全部 ok（controller 24.9s、model 22.5s、relay/common 0.2s、relay/helper 23.5s、service 25.1s）。
- `go test ./dto` 与 `go test ./model` 的定向用例（能力优先级表、观测合并/节流/清除、渠道保存保留）在对应提交时已跑通，包含在本次全量套件内。

前端（web/default，bun）：

- `bun run lint`：退出码 0，0 error（20 个既有 warning，均不在本次改动文件）。
- `bun run format:check`：新面板文件首轮报格式问题，`bunx prettier --write` 修正后复查通过，并并入前端提交（d1fbd115e）。
- `bun run typecheck`：退出码 0。
- `bun run build`：退出码 0（rsbuild 产物 + Safari 兼容性检查通过）。
- `bun test`：退出码 0，351 通过 / 0 失败（56 个文件）。
- `bun run i18n:sync`：en/zh 0 missing，新增 14 个词条为 en 源文与 zh 译文；fr/ja/ru/vi 以英文回退补齐。
- `go build ./...`：退出码 0。

## 剩余事项

- web/classic 主题没有 strip 开关与诊断面板；生产默认主题为 classic，如需在生产界面使用诊断入口需要另行实现。
- 生产环境未部署本次改动（需明确授权后按发布流程执行）。
