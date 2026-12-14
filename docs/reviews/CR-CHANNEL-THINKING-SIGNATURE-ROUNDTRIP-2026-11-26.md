# CR-CHANNEL-THINKING-SIGNATURE-ROUNDTRIP-2026-11-26

## 0. 范围与采样

- 采样时间：2026-11-26（+08）。工作区 HEAD 以本记录提交时的 `dev` 为准。
- 涉及代码：
  - `relay/channel/claude/relay-claude.go`：`RequestOpenAI2ClaudeMessage` 把
    OpenAI `assistant.reasoning_content` 还原为 Claude `thinking` 块（约 805-820 行）。
  - `relay/channel/claude/relay-claude.go`：`ResponseClaude2OpenAI` /
    `StreamResponseClaude2OpenAI` 把 Claude `thinking` 块还原为
    `reasoning_content`（约 982-1133 行）。
  - `relay/channel/claude/thinking_echo.go`：`ensureDeepSeekThinkingEcho`。
- 本记录只包含本地可证事实与明确的未覆盖边界；没有任何"真实 Anthropic 上游
  接受/拒绝无签名 thinking 块"的结论。

## 1. 本地可证事实

1. Claude 响应侧的 `thinking` 块带 `signature`（`dto.ClaudeMediaMessage.Signature`），
   但转换为 OpenAI 响应时只保留文本：`ResponseClaude2OpenAI` 写
   `reasoning_content`，`signature` 没有对应字段，必然丢弃。
2. OpenAI 请求侧没有签名字段：`RequestOpenAI2ClaudeMessage` 只能把
   `reasoning_content` 还原为无签名 `thinking` 块。当前实现对任意模型都会这样
   还原（门控只区分 DeepSeek 的补空块分支），不会伪造 `signature`。
3. 因此"Claude 上游 → OpenAI 协议 → Claude 上游"的往返里，原始 signature 在
   协议转换中不可恢复。这不是本次修复可消除的：OpenAI Chat Completions 协议
   没有承载该 opaque 状态的位置。
4. 用例 `TestRequestOpenAI2ClaudeMessage_DoesNotFabricateThinkingSignature`
   （`relay/channel/claude/relay_claude_test.go`）固化了第 2 条：还原出的块
   `Signature` 为空。

## 2. 未覆盖的真实上游边界

未知项：真实 Anthropic 上游（`api.anthropic.com`，或强制校验签名的
Anthropic 兼容上游）对"历史 assistant 轮次带无签名 thinking 块"的处理方式。

- 可能行为一：400 拒绝（例如签名必填/校验失败），请求失败；
- 可能行为二：仅在该轮工具循环需要回传时拒绝，其它情形忽略；
- 可能行为三：接受无签名块。

本仓库没有可验证的真实 Anthropic 上游：

- 渠道 225（`www.mcgrox.top-847-ds`，带 claude 系模型）当前停用，按任务约定
  不得启用；即便启用，它也是第三方 Anthropic 兼容中转，只能证明"该中转"
  的行为，不能代表官方上游。
- 生产实例运行 2026-09-08 构建，不在本记录范围内改动。

在拿到真实上游证据前：

- 不做行为推断，不新增"按模型名丢弃/改写 thinking 块"的门控；
- 现状属于 fail-closed：网关不伪造签名，若上游强制签名则请求在上游失败，
  不会被静默当作成功；
- 网关侧的替代方案（例如拒绝转换、丢弃块、把签名编码进 reasoning_content）
  都需要先确定第 2 节的行为，再决定，当前一律不实施。

## 3. 需要什么证据才能定论

在获得可用的真实 Anthropic 上游（或明确声明签名策略的兼容上游）后，用带
`tool_use` 的多轮历史做三组对照：

1. assistant 轮 `thinking` 块带真实 signature（上游原样返回）——基准；
2. 同文本、无 signature——观察是否 400 及文案；
3. 同文本、伪造 signature——观察是否 400 及文案（仅测试环境，禁止对生产）。

三组结果决定：保持现状、网关侧拒绝、丢弃块或实现签名缓存。在此之前，
相关代码路径以本文为准，不扩大也不收敛其行为。

## 4. 结论

- 已覆盖：转换层"不伪造签名"的约束与往返丢失 signature 的事实（本地用例）。
- 未覆盖：真实 Anthropic 上游对无签名 `thinking` 块的接受度；本记录不作为
  任何"已兼容/已修复"的依据。
