# CR: relaykit 迁移阶段 3（RelayInfo 实现 convmeta.Meta）

采样时间：2026-12-17
执行位置：独立 worktree `/Volumes/GLOWAY/code/new-api/relaykit-migration`，分支 `feat/relaykit-migration`
起点提交：`c03eb309f`（阶段 2 验收记录）
依据：`docs/superpowers/specs/2026-09-30-relaykit-migration-design.md` 阶段 3（实施口径以 §7.1 为准）

## 结论

阶段 3 的判据逐项满足：

1. **编译期断言通过**：`var _ convmeta.Meta = (*RelayInfo)(nil)` 在
   `relay/common/relay_info.go` 中声明并编译通过。
2. **13 个方法逐个落地**：`convmeta.Meta`（钉点 `789c97019` 口径）共 15 个方法，
   宿主 `RelayInfo` 已有 `AppendRequestConversion` 与 `GetEstimatePromptTokens` 两个，
   本阶段新增 13 个，含 `HasChannelMeta`（不是第 14 个）。
3. **两个新字段已声明**：`ReasoningConversion *dto.ReasoningConversionState`、
   `convOptions *convmeta.Options`（未导出）。
4. **换渠道后快照重建**：`InitChannelMeta` 置 `info.convOptions = nil`，
   用例证明重试到新渠道后 `ConvOptions()` 不再读到上一渠道的 `OpenRouterDialect`
   与 `ToolLossPolicy`。
5. **缓存语义按上游**：首次调用建快照、同一 relay 会话复用同一份快照。

relaykit 源码本阶段零改动；改动只在宿主侧（3 个文件）。

## 13 个方法与上游实现对照

上游实现读自钉点 `789c97019:relay/common/relay_info.go`（不是会漂移的 upstream/main）：

| 方法 | 钉点行号 | 本地依赖 |
| --- | --- | --- |
| `GetOriginModelName` | 825 | `OriginModelName`（已有） |
| `GetUpstreamModelName` | 844 | `ChannelMeta.UpstreamModelName`（已有） |
| `HasChannelMeta` | 851 | `ChannelMeta`（已有） |
| `GetChannelID` | 853 | `ChannelMeta.ChannelId`（已有） |
| `GetChannelType` | 860 | `ChannelMeta.ChannelType`（已有） |
| `GetIsStream` | 867 | `IsStream`（已有） |
| `GetReasoningEffort` | 871 | `ReasoningEffort`（已有） |
| `SetReasoningEffort` | 878 | `ReasoningEffort`（已有） |
| `ReasoningState` | 885 | `ReasoningConversion`（本阶段新增） |
| `EnsureClaudeConvertInfo` | 892 | `ClaudeConvertInfo`（改为 convmeta 别名） |
| `GetSendResponseCount` | 906 | `SendResponseCount`（已有） |
| `IncrSendResponseCount` | 913 | `SendResponseCount`（已有） |
| `ConvOptions` | 922 | `convOptions`（本阶段新增）+ `model_setting` 读设置 |

11 个是纯访问器，2 个（`ReasoningState`、`ConvOptions`）各依赖一个本地原本没有的字段。

## 与上游的两处刻意差异

| 差异 | 上游 | 本地 | 原因 |
| --- | --- | --- | --- |
| `PreserveEffortTail` | 接线 `model_setting.ShouldPreserveEffortTail` | 不接线（留 nil，即「从不保留」） | 本地尚无该设置项（改动清单 A4，阶段 4 落地）；`convmeta.Options` 的零值语义就是「从不保留」 |
| `InitChannelMeta` 里的推理字段 | 按请求重算 `ReasoningEffort`/`ReasoningConversion` | 不照抄 | 本地由各 relay handler 自己写 `info.ReasoningEffort`，照抄会覆盖既有赋值点；本阶段只加 `info.convOptions = nil` 这一行 |

`ClaudeConvertInfo` 改为类型别名 `= convmeta.ClaudeConvertInfo`，
`LastMessageTypeNone/Text/Tools/Thinking` 四个常量改为 `convmeta` 同名常量的别名，
与上游终态一致（上游把状态搬进 convmeta，宿主保留别名）。

## `service/convert.go` 的 22 处字段引用

本地原本用 4 张按 **Claude 块索引** 编排的 map 记录流式工具调用状态
（`ToolCallStarted`/`ToolCallIDs`/`ToolCallNames`/`ToolCallPendingArgs`）。
`convmeta.ClaudeConvertInfo` 的状态模型是一张 `ToolCallByIndex map[int]*ClaudeStreamToolCall`
加有序切片 `ToolCalls` 与按 id 的 `ToolCallByID`。

本阶段的改写把 4 张 map 合并成 1 张表，**键仍是 Claude 块索引**（不是 OpenAI tool index），
即本地原有的编排方式不变，只是每条记录从 4 个平行 map 值变成 1 个结构体：

- `ToolCallStarted[bi]` → `ToolCallByIndex[bi].Started`
- `ToolCallIDs[bi]` → `ToolCallByIndex[bi].ID`
- `ToolCallNames[bi]` → `ToolCallByIndex[bi].Name`
- `ToolCallPendingArgs[bi]` → `ToolCallByIndex[bi].PendingArguments`

新增私有助手 `claudeToolCallAt`（读）与 `ensureClaudeToolCallAt`（读或建）。
这一步只为让宿主继续编译并保持现有行为；阶段 4 切换到 relaykit 实现后本地主体删除，
届时由 relaykit 自己的「按 OpenAI tool index 编排」模型接管——两套编排方式的差异
会在阶段 4 的快照比对里显形。

## 验证（本轮实跑，命令与退出码）

```
go build ./...                                  exit=0
go vet ./...                                    exit=0
go test -count=1 ./...                          exit=0   （70 个包 ok，0 FAIL）
go test ./service -run TestGolden -count=1 -v   exit=0
    TestGoldenRequestConversion                 PASS（含 openai_to_claude、gemini_to_openai 两个子用例）
    TestGoldenResponseConversion                PASS（含 openai_to_claude、openai_to_claude_deepseek_thinking、openai_to_gemini）
    TestGoldenStreamConversion                  PASS（含 openai_to_claude、openai_to_claude_deepseek_thinking、openai_to_gemini）
go build -C relaykit ./...                      exit=0
go test -C relaykit -count=1 ./...              exit=0   （10 个包 ok，0 FAIL）
```

新增用例 `relay/common/relay_info_convmeta_test.go` 4 个，全部 PASS：
nil 接收者安全、渠道作用域读取、`EnsureClaudeConvertInfo` 同一实例、快照会话内复用、
换渠道后快照必须重建。

**反向验证**：把 `InitChannelMeta` 里的 `info.convOptions = nil` 去掉后，
`TestInitChannelMetaRebuildsConvOptionsForTheNewChannel` 变红，失败原因是
「期望与实际指向同一个对象」（快照未重建而不是别的原因），改回后恢复，文件逐字节还原。

## 遗留

| 项 | 内容 | 状态 |
| --- | --- | --- |
| A4 | `model_setting.ShouldPreserveEffortTail` 与 `convmeta.Options.PreserveEffortTail` 接线 | 未做，阶段 4 |
| 填充器 A | 写 `info.ReasoningConversion` 的思考等级后缀填充器（改动清单第 15 项） | 未做，阶段 4 |
| 阶段 4 前置 | `convmeta.Options` 的 `RetainEmptyReasoning`/`RetainReasoningInClaudeResponse` 钩子与宿主接线 | 未做，阶段 4 |

## 可复用经验

1. **「接口 N 个方法 − 本地已有 2 个 = 须新增 13 个」这种减法要能复算**。本轮用
   「grep 接口方法名 vs grep 本地 `func (info *RelayInfo)` 名字集合」的机械口径复核，
   确认交集恰好是 2 个、`HasChannelMeta` 落在 13 个之内（此前一轮评审曾把它误判成第 14 个）。
2. **照抄上游方法体不等于照抄上游的赋值时机**。上游在 `InitChannelMeta` 里按请求重算
   `ReasoningEffort`，本地由各 handler 自行赋值；照抄这一行会静默覆盖本地既有写入点，
   而且测试未必能发现——这类差异必须逐条写进记录，而不是并入「照抄」。
3. **别名化会连带改变字段语义**。`ClaudeConvertInfo` 从本地结构体变成 `convmeta` 别名后，
   4 张 map 合并成 1 张表，而两套模型的键空间不同（Claude 块索引 vs OpenAI tool index）。
   只做机械改名会悄悄换掉编排方式，所以本阶段显式保留本地键空间，把差异留给阶段 4 的
   快照比对显形。
4. **缓存类字段必须有「失效点」的用例**。`convOptions` 只写不失效时，同一进程内换渠道
   重试会读到上一渠道的设置；用例要断言的是「换渠道后拿到的是新快照」，而不只是
   「第一次调用能拿到非 nil」。
