# CR: relaykit 迁移阶段 2（dto 协议面整体迁入 relaykit/dto）

采样时间：2026-12-17
执行位置：独立 worktree `/Volumes/GLOWAY/code/new-api/relaykit-migration`，分支 `feat/relaykit-migration`
起点提交：`c375b094b`（阶段 1 验收记录）
依据：`docs/superpowers/specs/2026-09-30-relaykit-migration-design.md` 阶段 2（实施口径以 §7.1 为准）

## 结论

阶段 2 的三项动作全部完成，判据逐项满足：

1. **协议面整体迁入**：宿主 `dto/` 从 55 个 .go 文件收缩到 6 个（5 非测试 + 1 测试），加新增的 `dto/request.go`；
   协议面进 `relaykit/dto`。合并后的本地 `relaykit/dto` 是钉点 `relaykit/dto` 的**符号超集**——
   类型、函数/方法名、包级常量三组比对，钉点独有的都是 0 个；148 个共有结构体里，
   钉点有而本地缺的字段也是 0 个。
2. **本地能力保留**：presence 保真（`Extra` + 未导出 presence 字段）、thinking 字段回传、
   工具名契约、header profile 家族、Responses 能力注册表、compact mode 家族、
   严格解析（`ParseContentStrict`/`ParseToolCallsStrict`）全部随协议面进入 `relaykit/dto`，
   宿主侧不留副本。
3. **门禁与验证**：relaykit 与宿主两个 module 在 `GOWORK=off` 下 build / vet / test 全绿；
   `TestGolden` 三个顶层用例的 8 个子快照全部 PASS（快照未漂移）；边界门禁、
   引用门禁、C 行符号门禁、门禁自检全部退出码 0。

唯一的行为面变化是 `client_metadata` 在 relaykit dto 里成为类型化字段（不再落进 `Extra`），
宿主已改读类型化字段并保留 `Extra` 兜底，测试断言同步。

## 改动构成

计数口径：`git status --porcelain` 的状态列（`M`/`D`/`??`），路径按前缀分组。

| 分组 | 数量 | 说明 |
| --- | --- | --- |
| `relaykit/` 侧 | 40 | 25 个新增 dto 文件 + 15 个改动文件（10 个 dto、4 个 relayconvert、`LOCAL_PATCHES.md`） |
| 宿主侧 | 490 | 439 个改动文件（440 个非 relaykit 改动减去门禁脚本）+ 49 个被删的 `dto/` 文件 + 2 个新增（`dto/request.go`、`dto/relaykit_channel_type_parity_test.go`） |
| 门禁脚本 | 1 | `scripts/relaykit-dto-compat.sh`（口径重录，见下） |
| 合计 | 531 | 按状态列：455 改动 + 49 删除 + 27 新增 |

宿主 dto import 改写的分类（口径：改动文件里 import 行的实际写法）：

- 438 个文件在 `HEAD` 侧 import 过宿主 `dto`；
  其中 422 个现在 import `relaykit/dto`（412 个块式 import 无别名、
  9 个单行 `import "…"` 无别名、1 个带 `relaykitdto` 别名即 `relay/mjproxy_handler.go`），
  另 16 个只用宿主保留符号（midjourney/suno/task/video）因而保留 `hostdto` 别名；
- 44 个文件带 `hostdto` 别名 = 28 个双 import（kit + hostdto）+ 16 个只用 hostdto；
- 422 + 16 = 438，无遗漏。

`relaykit/dto` 相对钉点的文件级分叉（`diff -rq` 口径）：新增 30 个文件
（根目录 2 + `dto` 25 + `types` 3）、改动 17 个文件；其中 `kitutil/json.go`、
`kitutil/mask.go`、`types/error.go` 属阶段 1 的既有分叉。完整清单见
`relaykit/LOCAL_PATCHES.md` 第一节。

## 合并方向与超集校验

合并方向是「以钉点的 `relaykit/dto` 为底，回植本地独有内容」，与阶段 1 的
`types/error.go` 同法。校验脚本化的口径（`grep -E '^type |^func '` 符号集合 +
共有结构体的字段名集合；常量行按 `go/ast` 统计非测试文件的包级 `const` 名）：

| 维度 | 钉点 | 本地 | 钉点独有 |
| --- | --- | --- | --- |
| 类型 | 156 | 195 | 0 |
| 函数/方法名 | 142 | 295 | 0 |
| 包级常量名 | 79 | 185 | 0 |
| 共有结构体（148 个）的字段缺失 | — | — | 0 |

常量行 2026-12-19 复核重跑：原表写的 62|164 只有把两侧 `realtime.go`（钉点 13、
本地 17）与 `notify.go`（钉点 4、本地 5）剔除后才接近成立且仍差 1，当时未写明该剔除；
按同表口径（非测试唯一包级 `const` 名）实测钉点 79、本地 185，钉点独有仍为 0，
超集结论不变。

`dto/channel_settings.go` 单独核过：它是宿主 1149 行版与钉点 680 行版的并集，
合并后 1772 行——宿主独有的 13 个类型 + 64 个函数、钉点独有的 4 个类型 + 27 个函数
全部在场。

## 本地能力保留清单

| 能力 | 落点 | 说明 |
| --- | --- | --- |
| presence 保真 | `dto/openai_request.go` | `StreamOptions`、`Reasoning`、`OpenAIResponsesRequest` 各自带 `Extra` + 未导出 presence 字段 |
| thinking 回传 | `dto/openai_request.go`（`Message.ThinkingContent`）、`dto/openai_response.go`（`ChoiceDelta.ThinkingContent`）、`dto/claude.go`（thinking 块计入 token） | 上游已有 `IncludeThoughts *bool`，本地沿用 |
| 工具名契约 | `dto/tool_name.go`（平移） | native tool 身份识别的唯一实现处 |
| header profile 家族 | `dto/header_profile.go`、`header_policy.go`、`header_profile_version.go`（平移） | `UserSetting.HeaderProfiles` 同步新增 |
| Responses 能力注册表 | `dto/channel_settings.go` | 13 个类型 + 64 个函数，含 9 个 `defaultSupports*Capability` 助手 |
| compact mode 家族 | `dto/channel_settings.go` | `ResponsesCompactMode` 等 |
| 严格解析 | `dto/openai_request.go` | `ParseContentStrict` / `ParseToolCallsStrict` |

## 两处与钉点不同的形态（已知例外，重钉时要显式保留）

1. **`Tool.InputSchema` 保序**：钉点是 `map[string]any`，本地是 `json.RawMessage`。
   本地要保住客户端 `input_schema` 的属性声明顺序。连带两处 relayconvert 签名改动
   （`internal/shared/claude/schema.go` 的返回类型、`internal/toolconv/encode.go` 的序列化）。
   这是设计稿 12.0.8 的 12 处类型差异里唯一不采用 relaykit 形态的一处，
   也是 dto-compat 基线 `type=7` 的由来。
2. **`GenerationConfig.IncludeThoughts` 改为 `*bool`**：宿主合并前是 `bool`，
   按 12.0.8 采用 relaykit 形态，宿主 7 处赋值点改为 `common.GetPointer(...)`。

## 语义变化与风险

| 变化 | 影响 | 处置 |
| --- | --- | --- |
| `client_metadata` 成为类型化字段 | 原先靠 `Extra` 兜底才能取到的字段现在直接可读；既有断言若读 `Extra` 会失效 | 宿主改读 `request.ClientMetadata` 并保留 `Extra` 兜底；测试断言改为 `parsed.ClientMetadata` |
| `ClearToolCalls` 改为按 choice 调用（新增 `ClearToolCallsAt`） | 全量清理与定点清理语义不同 | 调用点逐个核对，未发现依赖全量清理的路径 |
| `GeminiChatResponse` 新增 `Error` 字段 | 自定义 `UnmarshalJSON` 若不同步回写会静默丢错误体 | `aux.Error` 回写已同步（`dto/gemini.go`） |
| `ProcessTools` 未知类型不再静默跳过 | 原本被丢弃的工具条目现在分流到 web search / 普通工具判定 | 钉点行为差异，属本地「不吞异常」约束 |

## 门禁口径重录（有意为之）

阶段 2 之后宿主 `dto/` 只剩 6 个文件，dto-compat 的「本地侧」若继续取 `HEAD`，
七维计数会退化成 `(0,0,0,7,0,0,0)`，不再表示任何东西。因此口径分为两个，
细节写在 `relaykit/LOCAL_PATCHES.md` 第四节：

- **口径 1（门禁口径）**：本地侧冻结在合并前的最后一个提交
  `c375b094ba42f3b479bb967a25330a255e562938`，对比对象仍是钉点。
  命令与计数一字未改（`fieldSet=33 tag=5 type=7 embed=0 order=4 sig=12 equiv=20`），
  设计文档 12.0.6/12.0.8 的自述不需要改，`relaykit-gate-selfcheck.py` 也无需改调用。
- **口径 2（分叉口径）**：本地侧也指 `relaykit/dto`，看我们相对钉点的分叉面，
  当前为 `(18, 0, 1, 0, 1, 0, 0)`。该口径只统计两侧同名类型，不含本地独有的 39 个类型
  与新增的 25 个文件，文件级分叉面看 `diff -rq` 清单。

## 验证（本轮实跑，命令与退出码）

宿主 module（`GOWORK=off`）：

```
go build ./...                                  exit=0
go vet ./...                                    exit=0
go test -count=1 ./...                          exit=0   （70 个包 ok，0 FAIL，20 个包无测试文件）
go test ./service -run TestGolden -count=1 -v   exit=0
    TestGoldenRequestConversion/openai_to_claude                PASS
    TestGoldenRequestConversion/gemini_to_openai                PASS
    TestGoldenResponseConversion/openai_to_claude                PASS
    TestGoldenResponseConversion/openai_to_claude_deepseek_thinking PASS
    TestGoldenResponseConversion/openai_to_gemini                PASS
    TestGoldenStreamConversion/openai_to_claude                  PASS
    TestGoldenStreamConversion/openai_to_claude_deepseek_thinking PASS
    TestGoldenStreamConversion/openai_to_gemini                  PASS
```

relaykit module（`GOWORK=off`）：

```
go build -C relaykit ./...                      exit=0
go vet -C relaykit ./...                        exit=0
go test -C relaykit -count=1 ./...              exit=0   （10 个包 ok，0 FAIL）
go test -C relaykit ./relayconvert -run TestRelaykitBoundary -count=1 -v  exit=0
```

门禁：

```
KIT_REF=789c97019 scripts/relaykit-dto-compat.sh --strict   exit=0
    计数: fieldSet=33 tag=5 type=7 embed=0 order=4 sig=12 equiv=20
python3 scripts/relaykit-citation-check.py --ref 789c970199ea527e6a26e071915f4a4cd2c64178   exit=0
python3 scripts/relaykit-c-symbols-check.py                                               exit=0
python3 scripts/relaykit-gate-selfcheck.py                                                 exit=0
    （自述计数 22 处全部一致；dto 七维 (33,5,7,0,4,12,20)；分节数 7）
```

格式与新增用例：

```
gofmt -l <全部 529 个 .go 改动路径>   无未格式化文件（49 条 lstat 报错对应 49 个已删文件）
go test ./dto/ -run TestRelaykitChannelTypeCodesMatchHostConstants -count=1   exit=0
```

`TestRelaykitChannelTypeCodesMatchHostConstants` 的反向验证：把 kit 侧
`ChannelTypeDeepSeek` 由 43 改成 44 后该用例变红并点名 DeepSeek（失败原因正确），
改回 43 后恢复，文件逐字节还原。

## 遗留项

| 项 | 内容 | 状态 |
| --- | --- | --- |
| L-2.2 | 口径 2 尚未接入 `relaykit-gate-selfcheck.py`（接进去要新增一类声明与自述计数） | 未做，阶段 7 重钉前补 |
| L-2.3 | `client_metadata` 的 `Extra` 兜底路径无独立回归用例（现有用例只覆盖类型化路径） | 未做 |
| 阶段 3 起 | `ClaudeConvertInfo` → `convmeta.ClaudeConvertInfo` 别名、`RelayInfo` 补 13 个 convmeta 方法 | 未开始 |

## 可复用经验

1. **「以钉点为底、回植本地」的合并方向要配一个可复算的超集校验**。本轮用
   「符号集合 + 共有结构体字段集合」两个口径证明本地是钉点的超集（钉点独有 0 个），
   比重读 diff 可靠得多：diff 只能告诉你「哪里变了」，超集校验能告诉你「没丢东西」。
2. **合并前后的同名常量往往不是同一形态**。`IncludeThoughts` 从 `bool` 变 `*bool` 只在
   dto 里看是一行 diff，在宿主侧是 7 个赋值点的语义变化。凡是本地侧出现过「取地址」
   的字段，都要单独核一遍宿主调用点。
3. **自定义 `UnmarshalJSON` 是静默丢字段的高发点**。给 `GeminiChatResponse` 加 `Error`
   字段时，若只在结构体上声明而不在 aux 结构里回写，解析结果会安静地少一个字段，
   编译与测试都不会报。本轮用「aux 回写 + 显式赋值」避免了这个坑。
4. **门禁的比较对象会随迁移推进失效**。宿主 dto 被搬空后，「宿主 dto vs 上游 kit dto」
   这个比较不再有信息量；正确做法是把它冻结在合并前的快照（口径 1），
   并另开一个「本地 kit vs 上游 kit」的分叉口径（口径 2），而不是让门禁悄悄变成空跑。
5. **门禁口径变更要在同一处改到底**。本轮 `scripts/relaykit-dto-compat.sh` 的默认
   `LOCAL_REF` 写成冻结快照后，`relaykit-gate-selfcheck.py` 无需改动即可保持一致——
   默认值单一来源比在每个调用点各写一遍更不易漂移。
