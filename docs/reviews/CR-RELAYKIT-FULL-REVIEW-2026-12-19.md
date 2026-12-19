# CR：relaykit 迁移全维度全场景循环评审（第 1 轮处置 + 第 2 轮复评）

- 日期：2026-12-19
- 评审对象：worktree `/Volumes/GLOWAY/code/new-api/relaykit-migration`，分支 `feat/relaykit-migration`
- 评审起点：`6b83380d4`（相对 `origin/dev` 净改动 790 文件）
- 对照基线：`7f5a49e17`（dev 旧 HEAD，本地语义来源）；上游对照 `upstream/main`，relaykit 钉点 `789c97019`
- 处置提交：`3ade99c19`、`d3078b5d1`、`fd9007f14`、`4c8c34a3e`、`662004f81`、`3f62439f2`

## 1. 范围与环境

评审覆盖三层：

1. 本地开发状态：`feat/relaykit-migration` 相对 dev 的全部改动（宿主 790 文件 + `relaykit/` 独立 module）。
2. 测试环境：compose project `relaykit-review`（`127.0.0.1:3003` / PG `5435` / Redis `6382`，数据目录 `.dev-docker/runtime/relaykit-review`），镜像 `new-api-local:relaykit-review` 构建自本分支 HEAD。**未触碰 3001 的 `new-api-dev-isolated` 栈**。
3. 门禁：`scripts/relaykit-citation-check.py`、`relaykit-gate-selfcheck.py`、`relaykit-doc-structure-check.py`、`relaykit-c-symbols-check.py`、`relaykit-dto-compat.sh`。

本轮只做评审与修复，**不 push、不合并、不改生产**。

## 2. 编排与中断处理

6 路独立只读评审并行：A 转换正确性、B 思考与协议后缀、C 渠道设置与配置、D 测试有效性、E 兼容性与回归、F 文档与补丁台账；另有 2 条转换器深度通道（Responses/Claude Messages、Chat/toolconv）。

中断按「读断点、续跑、最多两次」处理：A、F 两路在 429 额度耗尽时被中断，已用 SendMessage 要求从断点续跑并给出「已完成/剩余/最终计数」的收束结论；两个更早的重复通道（同范围）不再续跑，避免重复消耗。

**评审者结论不直接采信**：每条进入处置的结论都由本会话独立复核（代码证据、探针或变异测试）；未复核的写在「未核实」里，不计入计数。

## 3. 计数

| 级别 | 第 1 轮发现 | 已修 | 裁定保留 | 遗留/阻塞 |
| --- | --- | --- | --- | --- |
| P0 | 0 | 0 | 0 | 0 |
| P1 | 4 | 4 | 0 | 0 |
| P2 | 16 | 11 | 4 | 1 |
| P3 | 14 | 7 | 1 | 6 |

来源分布：P2 = A 路 8 + B 路 4 + E 路 3 + D 路 1；P3 = A 路 1 + B 路 3 + C 路 3 + D 路 5 + E 路 2。

## 4. P1 明细（全部已修）

| 编号 | 来源 | 问题 | 复核方式 | 处置 |
| --- | --- | --- | --- | --- |
| P1-1 | B、E 两路独立撞上 | Gemini 原生通道的思考后缀全量丢失：`ApplyReasoningModelSuffix` 先剥后缀写 `info.ReasoningConversion`，而 `gemini.ThinkingAdaptor` 只按 `info.UpstreamModelName` 的后缀匹配（此时已被剥掉），`generationConfig.thinkingConfig` 恒不生成；宿主零调用 `ApplyGeminiThinkingConfigChecked` | 读码确认调用链断点；5 条新测试先红（thinkingConfig 为 nil） | `3ade99c19`：按 upstream main 在 `ConvertGeminiRequest` 首行接入 `relayconvert.ApplyGeminiThinkingConfigChecked`，并把转换失败映射改为 `newConvertRequestFailedError`（客户端错误 400） |
| P1-2 | E | Claude 原生通道（aws/vertex/zhipu_4v/ali）丢失默认 `max_tokens` 与思考渲染：迁移把这两件事从 `claude_handler` 下沉到 `relay/channel/claude` 适配器，而这四个通道不经过该适配器。Anthropic schema 必填 `max_tokens`，Vertex/Ali 预期上游 400 | 读 upstream main 对照（其 aws/vertex/zhipu_4v 本就委托 claude 适配器）；8 条新测试先红 | `d3078b5d1`：aws/vertex/zhipu_4v 委托 `claude.Adaptor`（与 upstream 同形）；ali 的 Anthropic 兼容端点只补 schema 必填的 `max_tokens`（该端点服务 qwen/kimi/glm 等非 Claude 模型，不套 Claude 思考规则）；claude 适配器改用 `ClaudeSettingsSnapshot()` 取默认值，消除热更新数据竞争 |
| P1-3 | D | Claude→OpenAI 流式严格校验接线无 handler 级测试：删掉 `validateClaudeStreamEventForOpenAI` 与 `withNormalizedClaudeStreamStopReason` 两个调用，全仓测试仍全绿 | 变异测试（删调用后跑测试） | `4c8c34a3e`：新增 `relay/channel/claude/claude_stream_strict_wiring_test.go`（4 条），反变异验证 3 条变红 |
| P1-4 | D | OpenAI→Gemini 流式校验接线无测试：删掉 `NormalizeOpenAIFinishReasonsForGeminiStream` 与 `ValidateOpenAIStreamToolCallsForGemini` 两个调用仍全绿 | 同上 | `4c8c34a3e`：新增 `relay/channel/openai/gemini_stream_strict_wiring_test.go`（4 条），反变异验证 3 条变红 |

## 5. P2 明细

已修（11 条）：

| 编号 | 来源 | 问题 | 处置 |
| --- | --- | --- | --- |
| P2-1 | A | Claude→Chat 响应的 `tool_use.input` 缺失时产出 `"arguments": "null"`，且 Marshal 错误被吞；基线是 nil→`"{}"`、非对象报错 | kit 归一 `"{}"`（`fd9007f14`）；宿主 `ValidateClaudeResponseForOpenAI` 拒绝非对象 input（`4c8c34a3e`） |
| P2-2 | A | Gemini→Chat 响应的 `isToolCall` 声明在 candidates 循环外，一个候选的工具调用会把后续纯文本候选的 `finish_reason` 标成 `tool_calls` | 移入循环内（`fd9007f14`） |
| P2-3 | A | Gemini 无参数 `functionCall` 产出 `"null"`；Marshal 失败时静默丢掉整个工具调用 | 产出 `"{}"`；编码失败不再丢调用（`fd9007f14`） |
| P2-4 | A | `UsageFromGeminiMetadata` 缺 VIDEO 模态，且纯图片 prompt 会把总量回填成 TEXT（明细翻倍），与宿主 `buildUsageFromGeminiMetadata` 不一致 | 补 VIDEO、补 `ImageTokens == 0` 守卫（`fd9007f14`） |
| P2-5 | A | registry 的 Gemini→Chat 流式路径把本地 prompt 估计当实测 usage 挂到每个 chunk（与状态机无状态分支自相矛盾） | 只在 `HasGeminiUsageMetadataTokens` 为真时构造 usage（`fd9007f14`，反向验证：去掉门控后测试报 `PromptTokens:42`） |
| P2-6 | A | toolconv 解码对畸形 `functionDeclarations`（非数组、非对象条目）静默丢弃，工具声明无声消失 | 显式报错（`fd9007f14`） |
| P2-7 | A | toolconv 编码对无 schema 的函数工具输出 `"parameters": null` | 省略该键（`fd9007f14`） |
| P2-8 | B | 非流式 oai→gemini 的 tool call 校验用宽松 `ParseToolCalls()`，畸形 `tool_calls` 被当成空列表 | 改 `ParseToolCallsStrict`（`4c8c34a3e`） |
| P2-9 | B | 流式 oai→gemini 缺基线的 `tool_call.type` 校验 | 宿主前置校验补齐（`4c8c34a3e`） |
| P2-10 | B | 流式 oai→gemini 缺「并行调用必须带 index」与负 index 报错，kit 改成按 position 补 index | 宿主前置校验补齐（`4c8c34a3e`） |
| P2-11 | D | `dto/openai_request_zero_value_test.go` 随 dto 迁入 relaykit 时整文件删除，13 个用例全仓无承接 | 迁回 `relaykit/dto/openai_request_zero_value_test.go`（`662004f81`） |

裁定保留（4 条）：见 §7。

阻塞（1 条）：见 §8。

## 6. P3 明细

已修（6 条）：

| 编号 | 来源 | 问题 | 处置 |
| --- | --- | --- | --- |
| P3-1 | A | Claude→Chat 响应里 `choice.ReasoningContent` 的死赋值（随后被 `choice.Message.ReasoningContent` 覆盖） | 合并为一个写入点（`fd9007f14`） |
| P3-2 | B | `relay/convert_request_error.go` 注释写「其余按默认重试策略返回」，实现是 500 + SkipRetry | 按实现改正注释（`3f62439f2`） |
| P3-3 | B | `global.effort_tail_model_ids` 逃生舱只在旧后缀解析器生效，Responses 方向（`responses_handler`、`responses_reasoning_context`、openai 适配器）仍裁真实模型 ID 的等级尾 | 宿主 helper 补逃生舱判定（`3f62439f2`） |
| P3-4 | C | 渠道保存路径未调用已存在的 `ChannelOtherSettings.ValidateToolLossPolicy`，非法 `tool_loss_policy` 静默入库、运行时按默认 allow 降级 | 接入校验（`662004f81`） |
| P3-5 | C | `Channel.ValidateSettings` 未调用 `ChannelSettings.ValidateHTTPTransport`，非法 `http_protocol` / `http2_connection_shards` 组合静默入库 | 接入校验（`662004f81`） |
| P3-6 | D | CI 的 `-race` 作业不含 relaykit module（独立 module，宿主 `./...` 覆盖不到），转换层流式状态机与诊断收集器无竞态覆盖 | `repo-gates.yml` 增补 relaykit 竞态步骤（`3f62439f2`）；本机 `go test -race -C relaykit ./...` 全绿 |

第七条 P3 来自 E 路（relaykit 独立测试跑标准库 codec、生产跑宿主 jsonv2 codec），以宿主侧补测收口：`relay/dto_host_codec_test.go` 用宿主 `common.Marshal/Unmarshal` 复跑零值契约（`662004f81`）。

裁定保留（1 条）：`service/response_converter.go` 的响应方向不经 `withGinContext` 包装，媒体解析钩子在响应方向拿不到 gin 上下文——当前响应方向不做媒体解析，属潜伏项，记账不改。

遗留（6 条，均为测试基建/可维护性，无生产行为影响）：`skip` 计数器不计裸 `t.Skip`；codex folded SSE 用例 70ms/100ms 时序余量仅 30ms；golden 的 `-update` 可静默重写快照；渠道类型 parity 用例只硬编码 22 对；`scripts/relaykit-dto-compat.sh` 的 `LOCAL_REF` 钉在仅功能分支存在的提交、`KIT_REF` 默认随 upstream 漂移且未进 CI；`service/response_converter.go` 每个 chunk 全量复制诊断（O(chunks×diagnostics)）。

## 7. 裁定（不修，含理由）

1. **Gemini 流式 `finish_reason: ""` 的终止语义**：基线把「非 nil 即终止」，迁移后的 relaykit 要求「TrimSpace 后非空」才算终止（B 路 P2）。保持上游形态：基线语义会在上游中途发空 `finish_reason` 时把流截断，而 relaykit 的 `Finalize` 在流结束时为未结束 choice 补 STOP 终止帧，客户端仍能拿到终止块。基线的提前截断是缺陷而非保护。
2. **relaykit 内 Gemini 未知 `finishReason` → `content_filter`**（A 路 P2）：宿主已有前置严格层 `validateGeminiChatResponseForOpenAI`（`relay/channel/gemini/response_strict.go`）对未知值 fail-closed，kit 保持上游宽松映射，与本仓「宿主严格层 + kit 转换」的既定分工一致。
3. **`usage.billing_usage` 新增可见字段**（E 路 P2）：批 2 CR 已裁定采用上游终态并重录 golden，不重复评审。
4. **请求转换失败的状态码 400→500**（E 路 P2）：`relay/convert_request_error.go` 与 upstream main 同形（上游同样对非客户端错误返回 500 + SkipRetry），且本轮已把 Gemini 转换失败的调用点对齐 upstream 的 `newConvertRequestFailedError`。

## 8. 遗留与阻塞项

| 编号 | 问题 | 影响 | 状态 |
| --- | --- | --- | --- |
| BLK-1 | `global.effort_tail_model_ids` 与 `ThinkingModelBlacklist` 的 `re:` 正则语法未接入 `web/default`、`web/classic` 的设置页（本分支 `b1c28f24c` 新增该设置） | 逃生舱只能经 `/api/option` 接口写入；默认 5 项对 OpenAI 模式仅 `gpt-5.1-codex-max` 生效，运营侧无法自助调整 | **待用户决策**：是否在本轮补两前端入口（两个前端的 lint/typecheck/build 验证成本较高） |
| BLK-2 | `relaykit/dto/channel_settings.go` 的 `AdvancedCustom`（任意 `upstream_path`）等新字段并入宿主 DTO 后未接线 | 当前无生产读取点，不产生行为差异；将来接线时必须补 allowlist 校验 | 记账，后续接线时随接线一并补校验 |
| TODO-1..6 | §6 列出的 6 条 P3（测试基建与可维护性） | 无生产行为影响 | 后续批次 |

## 9. 验证记录

本轮实际执行（退出码均为 0）：

```
GOWORK=off go build ./...                                  # 宿主
GOWORK=off go test ./relay/... ./service/... ./common/... -count=1
GOWORK=off go test ./controller/ ./model/ -count=1
GOWORK=off go test -C relaykit ./... -count=1
GOWORK=off go test -race -count=1 -timeout 20m -C relaykit ./...
python3 scripts/relaykit-citation-check.py --ref 789c97019  # 87/87、宿主 152/152、upstream-full 47/47、sha 47/47、裸引用 67/67（未解析 3）
python3 scripts/relaykit-gate-selfcheck.py
python3 scripts/relaykit-doc-structure-check.py
python3 scripts/relaykit-c-symbols-check.py
```

新增用例 33 条（全部先红后绿），另从基线迁回 13 条 dto 用例（承接补齐，迁移后直接通过）；其中 8 条做反变异验证（删掉生产调用点后必须变红）。golden 快照重录 10 个 stream 快照，逐个 diff 确认差异只有 usage 由估计值变 null。

citation 门禁必须带 `--ref 789c97019`：脚本默认 ref 是会漂移的 `upstream/main`，
不带参数运行当前退出码为 1（relaykit 组 78/87，9 处「引用行为空白」）。这是设计稿
§7「版本锚定 / 行号引用的机械核对」段已记录的既有状态（第 40 轮实测），不是本轮
回归；`scripts/relaykit-gate-selfcheck.py` 内部本来就按设计稿声明的锚点跑
（`UPSTREAM_PIN`），故自述计数比对仍然全绿。

## 10. 经验

1. **迁到独立 module 的 DTO 测试会整体消失**：dto 迁 relaykit 时，测试文件随目录一起搬走，但「搬走」不等于「承接」——原仓库的 `dto/` 目录消失后，全仓检索找不到等价断言。迁移验收要把「原测试文件 → 新位置」的映射逐个核对。
2. **「宿主严格层 + kit 转换」的双层架构里，kit 的宽松语义不是缺陷**：评审者把 kit 的宽松 default 报成 P2 的比例很高；正确判据是宿主是否在调用前 fail-closed。已 fail-closed 的记为裁定，不重复加厚 kit。
3. **接线缺失要用变异测试判定**：本轮两条 P1（严格校验接线无测试）的共同特征是「删掉调用，全仓仍绿」。这类缺陷只能靠「删调用后测试必须变红」发现，读代码看不出来。
4. **填充器与渲染器必须成对**：后缀填充器（剥后缀、挂意图）与协议渲染器（把意图渲染成 provider 字段）分离后，只接渲染器或只留填充器都会让后缀静默失效；评审时按「意图 → 字段」的链路逐跳查。
