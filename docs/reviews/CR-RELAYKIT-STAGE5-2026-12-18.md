# CR: relaykit 阶段 5（核验）

采样时间：2026-12-18。执行分支：`feat/relaykit-migration`。
对应设计稿阶段表第 5 行（只做核验，不落地）：`matchAnyRegex` 空模式语义
文档化、响应方向 reasoning 暴露门控的位置语义；两项均已核验。

## matchAnyRegex 空模式语义

- 代码：`service/openaicompat/regex.go` 的 `matchAnyRegex`——`s == ""` 恒
  不匹配；`len(patterns) == 0` 匹配全部非空模型名；非法正则条目跳过。
- 与上游差异：上游 `matchAnyModelPattern` 对空 patterns 返回 false。迁移后
  保留本地语义（设计稿 12.8 的定案），本次在函数注释中显式写明，避免跟进
  上游时被静默替换。
- 配置文档：`docs/architecture/protocol-conversion-webui-design.md` §4.1
  「提示信息」原文「模型正则为空或渠道范围为空时，规则不会命中」与代码不符
  （空正则实际匹配全部非空模型），已改为「模型正则为空时匹配全部非空模型名；
  渠道范围为空时规则不会命中」。`web/classic` 的管理页提示文案
  （`ProtocolConversionPolicyEditor.jsx`）与 `web/default` 的模型正则说明
  （`Leave empty to match all non-empty model names…`）已与代码一致，未改。

## 响应方向 reasoning 门控位置

门控必须在内容块索引分配之前（设计稿 12.4.1/12.4.4），后置过滤会留下索引
空洞。核验证据（本轮实跑）：

- 代码位置：`relaykit/relayconvert/internal/oai_chat/to_claude_messages_resp.go`
  的流式分支在 reasoning/text 二选一之前、两个 `stopOpenBlocksAndAdvance()`
  调用之前做 `retainReasoningInClaudeResponse` 判定（报回时行 261，首个
  索引推进在 273）。
- 快照证据：`service/testdata/golden/stream/openai_to_claude.golden.json`
  （非 DeepSeek，门控关闭）事件序列为 text 块 index 0（4 个事件）、tool_use
  块 index 1（4 个事件）、message_delta、message_stop——被抑制的 reasoning
  没有占用 index 0，后随 text 顺移即失败；`stream/openai_to_claude_deepseek`
  快照（门控开启）reasoning 以 thinking 块进入下标序列。
- 用例证据：`relaykit/relayconvert/internal/oai_chat/to_claude_messages_resp_gate_test.go`
  覆盖门关闭抑制、门开启保留、nil 钩子保留、抑制不留索引空洞、同 chunk text
  不被丢弃（阶段 4 批 2 落地，本阶段复核仍绿）。

## 验证

| 命令 | 退出码 | 结果 |
| --- | --- | --- |
| `GOWORK=off go test -p 2 ./... -count=1` | 0 | 宿主 70 个包 ok |
| `GOWORK=off go test -C relaykit ./... -count=1` | 0 | relaykit 11 个包 ok（含两个门控方向快照） |

边界：本阶段只核验语义与文档，无 relaykit 源码改动；未连真实渠道，门控在
真实 Anthropic 上游的表现仍属阶段 6/7 渠道验收范围。
