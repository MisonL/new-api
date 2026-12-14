# 孤儿工具调用历史修复（渠道级，v2）

日期：2026-11-26
分支：dev
范围：`relay/`、`relay/common/`、`service/`、`controller/`、`dto/`、`web/default`、`web/classic`

## 1. 问题

上游（如 DeepSeek 兼容网关）会拒绝两类 OpenAI 形状的工具历史：

- assistant 带 `tool_calls`，后面没有紧邻的 `tool` 回复；
- 出现 `tool` 回复，但前面没有认领它的调用。

客户端会话经常在被中断、被裁剪或由不同 SDK 拼接后留下这种历史，表现为同一会话在部分渠道稳定 400（`insufficient tool messages following tool_calls message` / `Messages with role 'tool' must be a response to a preceding message with 'tool_calls'`），客户端无法自行恢复。生产渠道 222 的失败日志此前已确认这一形态（见 P1-1/P1-2 的现场证据）。

## 2. 契约

- 渠道级开关 `dto.ChannelSettings.RepairToolHistory`（JSON 字段 `repair_tool_history`），存放于现有单数 `channels.setting` 列，默认 `false`。无数据库结构变更，三库兼容。
- 仅做"删除"，不补造、不重排、不改写幸存字段。
- 执行点固定在 `param_override` 之后、真正发出上游请求之前，共三处：
  1. `relay/compatible_handler.go` `TextHelper` 普通分支；
  2. `relay/claude_handler.go` `ClaudeHelper` 普通分支（仅当最终 body 是 OpenAI 形状；无工具字段的普通 body 记 `no_tool_fields`、Claude 原生块记 `claude_shape` 跳过）；
  3. `relay/chat_completions_via_responses.go` `chatCompletionsViaResponses`，覆盖 OpenAI→Responses 与 Claude→Responses 两条桥接。
- pass-through（全局或渠道级）不重写 body，只在开关打开时记录 `skipped/passthrough` 审计。
- 严格解析：`tool_calls` 不是数组、元素不是对象、`id` 非字符串等畸形输入返回 `invalid_request`（400）并携带 SkipRetry，避免换渠道重复失败。空/空白 `call id` 按"丢弃该调用并计数"处理，不报错；重复 `call id` 整组丢弃并计入 `ambiguous_call_ids`。
- 幸存调用与消息以原始 JSON 片段重组，未建模字段与 `arguments` 原始文本原样保留；完整批次零改动（逐字节返回原 body）；输入切片不被修改；对修复结果再跑一次零改动。
- 修复清空全部消息时显式失败（`invalid_request`），不发出空历史。
- 审计写入 `logs.other.tool_history_repair`（`algorithm/entry/status/reason/dropped_tool_calls/dropped_tool_messages/dropped_messages/ambiguous_call_ids`），只记计数不记内容；成功路径由 `GenerateTextOtherInfo` 写入，失败路径由 `recordRelayErrorLog` 写入；`InitChannelMeta` 每次渠道尝试重置，重试不串场。
- 计费：`CountToken` 打开且 body 确实变化时，按修复后的出站 OpenAI 请求重算工作估算（`EstimateRequestToken`）；表达式计费的入站 `BillingRequestInput` 不变。`CountToken` 关闭时绝不写入估算（写 0 会低估预扣与结算）。重试换到未修复渠道时，工作估算回到入站基线。
- 前端 `web/default` 与 `web/classic` 都能读写该字段并往返保存；classic 的 `setting` 由固定字段列表重建，已同步补齐。

## 3. 实现位置

- 纯函数：`relay/common/tool_history_repair.go`（`RepairOpenAIToolHistory`、`HasOpenAIToolHistoryMarkers`、`LooksLikeClaudeMessagesBody`、`ToolHistoryRepairStats`、`ToolHistoryRepairAlgorithm = 1`）。后续网关诊断任务复用同一函数与口径。
- 尝试级封装：`relay/tool_history_repair.go`（`applyToolHistoryRepair`、`recordToolHistoryRepairSkipped`、`restoreWorkingEstimate`、`recomputeEstimateAfterRepair`）。
- `relay/common/relay_info.go`：`RelayInfo.ToolHistoryRepair`、基线估算与覆盖标记；`InitChannelMeta` 回滚估算并清空审计。
- `controller/relay.go`：预扣前写入基线估算；失败日志追加审计。
- `service/log_info_generate.go`：`AppendToolHistoryRepairInfo`/`AppendToolHistoryRepairInfoForLog`。
- `dto/channel_settings.go`：`RepairToolHistory bool \`json:"repair_tool_history,omitempty"\``。

## 4. 验证

### 4.1 单元与集成测试

命令与结果（2026-11-26，本工作区）：

```
go test ./controller ./model ./relay/common ./relay/helper ./service ./relay -count=1
ok controller 25.969s
ok model 21.664s
ok relay/common 0.102s
ok relay/helper 23.435s
ok service 28.029s
ok relay 7.501s
```

新增测试：

- `relay/common/tool_history_repair_test.go`：S1-S10 形状、媒体内容、推理内容保留、重复 id、空 id、空/null `tool_calls`、畸形输入、legacy `function_call` 不触碰、扩展字段保留、幂等与输入不变、清空报错、批次边界、形状判定。
- `relay/tool_history_repair_test.go`：开关关闭无副作用、pass-through/非 OpenAI 形状跳过、畸形与空历史 fail-closed 且 SkipRetry、改动计数、CountToken 关闭不覆盖估算、重试恢复基线、`InitChannelMeta` 重置。
- `controller/relay_tool_history_repair_test.go`：真实 handler + httptest 上游。覆盖 OpenAI→Chat（开/关/pass-through/畸形不上游/空历史/流式）、Claude→Chat、OpenAI→Responses 桥接、换渠道重试归属、流式无 usage 结算使用修复后估算、`param_override` 删除回复后重造孤儿、`processChannelError` 失败审计。
- `service/channel_health_test.go`：修复失败（400 `invalid_request`）归类为 request/ignore，不冷却、不禁用渠道。
- `web/default/src/features/channels/lib/channel-form.test.ts`：`repair_tool_history` 创建/更新/回读往返。

### 4.2 反向验证

用 `go test -overlay` 把 `RepairOpenAIToolHistory` 替换为"原样返回"的桩（不改动工作区文件），确认测试因正确原因变红：

- `TestApplyToolHistoryRepairRecordsChangedCounts`、`TestApplyToolHistoryRepairKeepsEstimateWhenCountTokenOff`：失败于仍含 `tool_calls`、状态仍为 `unchanged`。
- `TestTextHelperRepairsOrphanToolHistory`、`TestClaudeHelperRepairsOrphanToolHistory`、`TestChatViaResponsesRepairsBeforeConversion`：失败于上游仍收到 `call_orphan`/`call_claude_orphan`（桥接请求 `input` 中保留 `function_call`）。
- `TestToolHistoryRepairDoesNotLeakAcrossChannelRetry`：失败于首个渠道未修复。
- `TestStreamSettlementUsesRepairedEstimate`：失败于两次结算 `prompt_tokens` 相等（20 vs 20）。
- `TestToolHistoryRepairRunsAfterParamOverride`：失败于上游仍收到被 override 删掉回复后留下的 `call_kept`。

### 4.3 前端

```
cd web/default
bun test src/features/channels/lib/channel-form.test.ts   # 11 pass / 0 fail
bun run lint                                              # exit 0，0 errors（22 条既有 warning，均不在本次文件）
bun run typecheck                                         # exit 0
bun run build                                             # exit 0
bun run i18n:coverage                                     # 通过
bun run i18n:complete                                     # 通过（补齐 fr/ja/ru/vi 译文后）
cd web/classic
bun run build                                             # exit 0，Safari 兼容性检查通过
bun x prettier --check EditChannelModal.jsx locales/*.json # 通过
```

### 4.4 隔离环境真实验收

环境：`deploy/compose/dev-isolated.yml`，重建镜像 `new-api-local:dev`，`/new-api --build-info` 为 `commit=35b747bd231d0b26a1d6d6087d7b95ee70c81e04-dirty`（HEAD `35b747bd2` + 本任务未提交改动），`/api/status` 正常。

准备：在隔离库建立两个渠道副本，密钥与 base URL 取自生产渠道 222/224（只读复制，未打印、未改动生产渠道）：

- 9222：`https://api.straitapi.com`，`deepseek-v4.1-flash`，`repair_tool_history=true`，priority 100；
- 9224：`https://motoapi.com`，`deepseek-v4.1-flash`，`repair_tool_history=false`，priority 90。

用管理员的 API 令牌按渠道后缀（`sk-<key>-<channelId>`）发 `/tmp/tc_S*.json` 探针（S1-S10、S13），结果：

```
shape                      ch=9222(修复开) ch=9224(修复关)
tc_S1_valid                200             200
tc_S8_reversed             200             200
tc_S2_orphan               200             400
tc_S3_partial_parallel     200             400
tc_S4_intervening          200             400
tc_S5_orphan_tool          200             400
tc_S6_dangling_last        200             400
tc_S7_partial_then_user    200             400
tc_S9_duplicate_reply      200             400
tc_S10_extra_tool_after    200             400
tc_S13_shim_parallel       200             400
```

同一形状在 9222 得到真实补全（如 S2 返回 `chat.completion`，`prompt_tokens=279`），在 9224 得到上游 400（错误日志 `upstream_request_path=/v1/chat/completions`，`content` 为上游原文拒绝信息）。

日志审计（隔离库，近 30 分钟）：

- 9222：11 条消费日志，11 条带 `tool_history_repair`；
- 9224：2 条消费日志与 9 条错误日志，均无 `tool_history_repair`（开关关闭时字段不可见）。

验收后已删除 9222/9224 副本渠道与临时令牌，日志行保留作为记录。

## 5. 边界与未覆盖

- 只处理 OpenAI 逻辑消息形状（`tool_calls`/`tool_call_id`）。Claude 原生 `tool_use`/`tool_result` 块出站（type=14 原生渠道）按设计跳过；Claude→OpenAI 转换层自身的显式报错（缺 id/name、缺 `tool_use_id`）仍先于修复发生。
- 空/空白 `tool_calls[].id` 是丢弃而非报错；上游仍可能因其它语义拒绝，修复不承诺"任何孤儿历史都能成功"。
- legacy `function_call`/`function` 角色不参与配对。
- `CountToken` 打开时，修复后的估算依赖 `EstimateRequestToken`；流式无 usage 的结算使用该估算（已用结算 `prompt_tokens` 差异验证），有 usage 时以 usage 为准。
- 生产未部署：本记录只证明源码与隔离环境行为，正式环境仍是旧二进制。
- `web/classic` 没有组件测试基座：字段读写按 `EditChannelModal.jsx` 中九处固定字段清单逐一核对并过 prettier，未做浏览器内保存操作验证；真正的保存链路由后端隔离环境探针覆盖。

## 6. 复现命令

```bash
go test ./controller ./model ./relay/common ./relay/helper ./service ./relay -count=1
cd web/default && bun test src/features/channels/lib/channel-form.test.ts && bun run lint && bun run typecheck
```
