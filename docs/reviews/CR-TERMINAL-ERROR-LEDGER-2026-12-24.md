# CR-TERMINAL-ERROR-LEDGER-2026-12-24 终态错误与限额摘要按尝试账本合成

采样时间：2026-12-24（Asia/Shanghai）。范围：`CR-RELEASE-REVIEW-2026-12-10.md`
显式遗留的第 5 项（终态错误合成），以及第三轮复核补充的「compact 可归因 400
被合成回退挤出终态候选列表」。代码提交 `3d577a027`，只改
`controller/relay.go` 与 `controller/relay_terminal_error_test.go`；未部署、未重启生产。

## 1. 根因

- `markResponsesCompatibilityChannelSkip` 把协议预检跳过的 503 哨兵
  （`channel:model_mapped_error`）写进 `relayInfo.LastError`，覆盖了上一次真实上游失败。
  `getChannel` 耗尽分支优先返回该哨兵；`hasResponsesRoutingPreflightSkip` 又对任何
  routing skip（包括 `max_prompt_tokens_exceeded`）为真，导致限额摘要被协议分支抢先返回。
- 即使进入限额摘要分支，`promptTokenLimitExhaustedError(..., info.LastError)` 拿到的也是
  哨兵：摘要中的「上一错误」变成协议哨兵，状态码按 503 哨兵采纳，真实 429/5xx 与
  `Retry-After` 丢失。
- `pickTerminalRelayError` 的本地合成错误保护（`!relayErrorAttemptRecorded`）过宽，把协议
  哨兵也当成必须保留的本地终态，阻止了至少两次真实尝试时按账本档位选择，与
  `CR-RESPONSES-PROTOCOL-CAPABILITY-GATE-2026-11-27.md` §4 冲突；账本全为 5xx 时仍返回
  哨兵，而不是最后一次真实上游尝试。
- compact 合成回退在记录尝试错误前替换 `newAPIError`，触发回退的 compact 可归因 400
  从未进入账本，无法参与终态候选。

## 2. 修复

- `controller/relay.go`
  - 尝试错误在 compact 合成回退前先记入 `relayUpstreamErrorState`；回退返回不同错误时
    再记录最终错误（`relayErrorAttempt.sequence` 注释同步）。
  - 新增 `lastRecordedUpstreamError` / `exhaustionLastError`：耗尽摘要优先取账本中最后一次
    真实上游类别错误（`upstream_4xx` / `upstream_5xx` / `upstream_timeout` /
    `upstream_transport`）；没有账本记录时回退到非协议哨兵的 `info.LastError`。
  - `getChannel` 耗尽分支：存在 prompt-limit 跳过时不走协议哨兵早返回；限额摘要与
    no-available 消息改用账本上一错误，429/5xx 状态码与 `Retry-After` 沿用真实上游值。
  - `pickTerminalRelayError`：本地合成终态（限额摘要、无可用渠道、并发耗尽、bootstrap
    等待）保持原样；协议预检哨兵在至少两次真实尝试时让位给账本——有 4xx 按既有档位
    选择，全 5xx/超时/传输类回最后一次真实上游尝试（忽略尾部本地尝试）。单次真实尝试
    与纯协议跳过仍返回 503 哨兵，保持协议闸门 §4 的既有契约。
- 测试：新增 `TestPickTerminalRelayErrorUsesLedgerOverProtocolSkipSentinel`（4 个子例）、
  `TestRelayTerminalErrorPromptLimitSummarySurvivesProtocolSkip`、
  `TestRelayTerminalErrorKeepsLastUpstreamErrorOverProtocolSkip`、
  `TestRelayTerminalErrorKeepsCompactTrigger400OverFallbackFailure`；保留并继续通过
  `TestPickTerminalRelayErrorKeepsLocalSynthesizedTerminalError`。

## 3. 验证

- 先红后绿：新增用例在修复前失败（`go test` exit 1）。关键失败为：协议哨兵下
  `pickTerminalRelayError` 返回 503 哨兵而非账本 400/最后一次 5xx；限额摘要场景
  expected 429 / actual 503；compact 回退场景 expected 400 / actual 500。
- 修复后：
  - `gofmt -l controller/relay.go controller/relay_terminal_error_test.go`：0 行，exit 0。
  - `go vet ./controller`：exit 0。
  - 定向回归（终态选择、协议预检、限额摘要、compact 回退、429 跟进等匹配用例）：
    `go test ./controller -run 'TestPickTerminalRelayError|TestRelayTerminalError|TestResponsesPreflight|TestGetChannel.*Protocol|TestGetChannelExhaustsNonNativeResponsesChannelsWithProtocolError|TestRelayResponsesFailoverSkipsNonNativeChannel|TestGetChannelSkipsNonNativeResponsesInitialChannelAndSelectsCompatibleOne|TestGetChannelSelectsExtendedNativeResponsesChannelTypes|TestGetChannelPreservesModelNotFoundAfterCandidateExhaustion|TestGetChannelReturnsEncryptedReplaySkipErrorWithoutChannelWrap|TestFormatNoAvailableChannelErrorMessageIncludesLastError|TestChannelPromptTokenLimit|TestPromptTokenLimit|TestLogChannelPromptTokenLimit|TestExcludeChannelForRequest|TestWriteRelayErrorResponseEmitsRetryAfter|TestRetryResponsesCompactSyntheticSummaryRestoresModeOnFailure|TestResponsesCompactFallbackContextSnapshotRestoresFailedAttemptMarkers|TestResponsesCompactFallbackContextDoesNotRestoreSettingsAcrossChannels|TestRelayStopsAfterOneOutboundUpstreamRateLimitFollowup' -count=1`
    exit 0，`ok github.com/QuantumNous/new-api/controller 0.633s`。
- 反向验证（`go test -overlay` 注入修复前实现）：
  - 注入修复前工作树（HEAD + 过宽的本地合成保护）：exit 1；单元测试 3 个子例失败，
    限额摘要 expected 429 / actual 503，最后一次上游错误 expected 502 / actual 503，
    compact 触发 400 expected 400 / actual 500。
  - 注入 HEAD：exit 1；`TestPickTerminalRelayErrorKeepsLocalSynthesizedTerminalError`
    及上述 2 个单元子例与 3 个集成用例失败。恢复当前实现后全部通过。

## 4. 边界与未覆盖

- 单次真实尝试后进入全协议不兼容渠道，客户端仍得到 503 哨兵（协议闸门 §4 契约未变）；
  固定 `specific_channel_id` 路径未改。
- `param_override` 的 `last_error` 系列变量仍读 `info.LastError`，不在本项终态错误范围内。
- 宿主当时 load average 40.35、swap 已用 12471.75/13312MB，未跑全量 `./controller`
  包测试，只跑上述定向回归；未连接真实上游、生产环境或真实数据库。
- 无数据库、API、前端或配置变更。
