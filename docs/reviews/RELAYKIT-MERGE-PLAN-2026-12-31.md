# relaykit 并入 dev 的处置方案（2026-12-31，方案已定、执行未开始）

- 分支 `merge/relaykit-dev-20261231`，起点 `feat/relaykit-migration` tip `effc6ba51`。
- 对当前 dev（`71f6534e5`）的实测：`git rev-list --left-right --count` = `139 93`；
  `git merge-tree --write-tree` 退出码 1，**11 个冲突文件**（交接时是 9 个，新增
  `relay/helper/common.go` 与 `relaykit/dto/channel_settings.go`）。

## 冲突与处置规则

| 文件 | 规模 | 性质 | 处置 |
| --- | --- | --- | --- |
| `service/convert.go` | 冲突区 793 行 | relaykit 把 2400 行 / 64 声明改成 43 行 / 7 声明的薄壳，dev 同文件 +27 行 | 取 relaykit 薄壳，把 dev 的 `9ee8dc4ba` 移植进 `relaykit/relayconvert/internal/claude_messages/think_tags.go`（主机侧 `relay/common/think_tag.go` 已由该提交同步） |
| `relay/channel/claude/relay-claude.go` | 冲突区 954 行 | relaykit 1751→735 行、41→24 声明；dev 增至 1810 行 / 44 声明 | 取 relaykit，把 `63910a576`、`9d1a6a1c4` 移植进 `relaykit/relayconvert/internal/oai_chat/to_claude_messages_req.go` 与 `to_claude_messages_req_strict.go`；`ClaudeResponseInfo` / `setMessageDeltaUsageInt` / `FormatClaudeResponseInfo` 三处副本（主机、`internal/claude_messages/to_oai_chat_resp.go`、`response_compat.go`）必须同步改 |
| `controller/channel.go` | 4 hunk / 127 行 | relaykit 把校验重构为 `validateChannelOtherSettingsContent(channelType, settings, passedHeaders) error`；dev 侧签名是 `([]string, error)`，且 dev 的 `bd203abd9` 往里加了 `validateMaxPromptTokensGuard` | 以 relaykit 的重构形态为准，把返回补上头名的能力与 max_prompt_tokens 校验一并接回去 |
| `relaykit/dto/channel_settings.go` | 6 行 | relaykit 有 `dto` 副本，dev 给宿主 `dto/channel_settings.go` 加了 `MaxPromptTokensGuardCeiling` 与注释更正 | 两侧副本同值同注释，禁止只做一侧 |
| `controller/channel_header_profile_test.go`、`channel_header_profile_validation.go`、`relay_terminal_error_test.go`、`relay/channel/claude/relay_claude_test.go`、`relay/helper/common.go`、`service/channel_affinity.go` | 各 5-6 行 | import 块：relaykit 换成 `relaykit/dto`、`relaykit/types`，dev 为新增代码加了 `relaycommon`/`constant`/`dto`/`service` | 取并集，再用编译剔除未使用 import；符号归属按「relaykit 侧一律用 relaykit 包」 |
| `docs/reviews/README.md` | 18 行 | 索引行并列新增 | 两侧都留，逐份 basename 比对缺口为 0 |

## 待移植的 dev 提交（决定合入语义的全部 3 个）

- `9ee8dc4ba` 块级 thinking 标签提取并接入 OpenAI 协议路径（`service/convert.go` +27、`relay/common/think_tag.go` +110、`relay/channel/openai/helper.go` +20，附 189 行测试）
- `63910a576` `reasoning_effort max` 支持与转换失败错误语义（`relay-claude.go` +94/-24、`relay/common/reasoning_effort.go` +15、`relay/compatible_handler.go` +24）
- `9d1a6a1c4` max 的放行同时看入站模型名（`relay-claude.go` +15、测试 +22）

## 合并后必须跑的验证（用户已选「全套 + 环境复建」）

1. `GOWORK=off` 下：`go build ./...`、`go vet ./...`、`go test ./... -count=1`、`-race` 五包。
2. `GOWORK=off go test -C relaykit ./... -count=1` + relaykit 侧 `-race`。
3. 5 个门禁脚本：`relaykit-citation-check.py --ref 789c97019`、`relaykit-doc-structure-check.py`、`relaykit-c-symbols-check.py`、`relaykit-dto-compat.sh --strict`、`relaykit-gate-selfcheck.py`。
4. 三库用例（`NEW_API_TEST_MYSQL_DSN` / `NEW_API_TEST_POSTGRES_DSN`）。
5. 复建评审栈 3003/5435/6382（配方见交接 §8）：容器内 `--build-info` 与 `git rev-parse HEAD` 逐字一致、`/api/status` 200、脏行复制探针被拒、401/503 错误面、magpie 真实生成 200；注意本机 magpie chat 会间歇故障，复验前先探一次。
6. 解冲突结果做一轮独立复评，再按用户拍板 push 开 PR 让 CI 跑。

## 仍未拍板（不阻塞合并，但影响发布说明）

- 默认黑名单两条（`moonshotai/kimi-k2-thinking`、`kimi-k2-thinking`）现在跨命名空间生效：接受并写进发布说明，还是收窄成只登记带命名空间条目。
- 阶段 7（上游重钉 `6e40d9a63`）是否列入本实施方案（设计稿 §7.1 明确不在本方案内）。
