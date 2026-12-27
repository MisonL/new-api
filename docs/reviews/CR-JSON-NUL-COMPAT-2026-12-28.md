# CR-JSON-NUL-COMPAT-2026-12-28 · JSON 请求体 NUL 兼容清洗

分支 `fix/json-nul-sanitization`，基线 `origin/dev` 的 `510ec4ba8`（v1.4.0）。
被评稿提交号：`f3d4961f7` -> `bee0cd1bb` -> `b7efbe609` -> `4d9bd026c` -> 本轮收尾提交。

## 1. 问题与判据

客户端发来的 JSON 请求体可能带 U+0000 文本，两种形态：JSON 里合法的 `\u0000` 转义，
以及协议非法的 raw NUL 字节。仓库的业务解码统一走 jsontext（`common.Unmarshal`），
它对字符串里的控制字符直接报错：

- raw NUL：解码报 `jsontext: invalid character '\x00' in string (expecting non-control character)`
- 选渠探测（`middleware.Distribute` -> `common.ProbeTopLevelStringFields` ->
  `readJSONString`）对任何 `b < 0x20` 直接报 `JSON string contains control character`
- Responses 的 opaque ingress（`ScanResponsesRequestMetadata`）共用同一扫描器

结论：清洗必须发生在**所有** JSON 扫描之前，而不只是协议解码之前；这是第一轮实现
（只挂在 `GetAndValidateRequest`）没生效的根因。

## 2. 现行设计

- `common/json_body_text.go` 单状态机 `jsonNULScanner`：`sink == nil` 只检测（不产生
  任何输出缓冲），否则输出清洗结果。检测与清洗共用同一套反斜杠奇偶规则，杜绝
  「预扫描说没有 NUL、清洗器却会改」的分歧。
- 三类语义：raw NUL -> U+FFFD 实体字符；活动 `\u0000` -> JSON 文本 `\ufffd`；
  字面量 `\u0000`（偶数反斜杠前缀）保持原样。
- 入口：`relay/helper.SanitizeAndLogJSONBody` 是唯一调用点，幂等（上下文标记
  `request_body_nul_scan_complete`），warn 每请求最多一条。挂在
  `middleware.Distribute`、`CodexResponsesOpaqueReplayIngress`、
  `KlingRequestConvert` / `JimengRequestConvert`、`GetAndValidateRequest` 与
  `GetAndValidateClaudeRequest`（后者覆盖不经 Distribute 的
  `/v1/messages/count_tokens`）。
- body 介质：只含活动转义的落盘 body 不改写（避免把数百 MB 回放体拉回内存，
  也保住 opaque 原文保留口径）；含 raw NUL 才重建 storage。上限取
  `max(configuredMax, size + 2*rawNULs)`，清洗输出长度恒为该值，最坏 3 倍且仅在
  body 含 raw NUL 时发生。

## 3. 评审轮次台账

| 轮次 | 被评稿 | 评审者 | 结论 |
| --- | --- | --- | --- |
| 1 | `24a1622a0` | 外部评审（Magpie 提案吸收） | P1 漏清洗、P1 合法 prompt 被改写、P2 边界 |
| 2 | `bee0cd1bb` + `b7efbe609` | 同轮修 | 单状态机统一检测与清洗；补到上游的隔离链路测试 |
| 3 | `b7efbe609` | 独立评审 subagent | P1 清洗挂在 Distribute 之后、P1 预扫描累积整份 body、P1 落盘 body 拉回内存、P2 上限新增 413、P2 转义改写、P3 若干 |
| 4 | `4d9bd026c` | 同上（delta 复评） | 主路径与内存/上限已确认修好；残留 P1 Responses ingress 与 jimeng、P1 落盘副本、P2 差分测试不成立、P2 错误分类与路径回显、P2 warn 覆盖、P3 若干 |
| 5 | `773a7a8e2` | 同上（delta 复评） | P0/P1 清零；P2-1 507 分支真实链路不可达、P2-2 ingress raw NUL 大 body 内存放大、P3 6 条 |
| 6 | 本轮收尾提交 | 待复评 | 见 §4 |

CodeRabbit CLI 那一路未跑：`coderabbit --usage` 显示 `Remaining 0 of 3`（滚动 1 小时
窗口，23 分钟后回满），按门禁规则记录为未覆盖，不改用其它云端评审顶上。

## 4. 本轮修的内容与证据

| 发现 | 处理 | 钉住它的测试 |
| --- | --- | --- |
| Responses ingress 在 Distribute 之前 400（P1-A） | 清洗前移到 `CodexResponsesOpaqueReplayIngress` 的 metadata 扫描之前 | `TestCodexResponsesOpaqueReplayIngressSanitizesRawNULBeforeMetadataScan`（direct compact、ordinary Codex turn） |
| kling / jimeng 适配器早于 Distribute 读 body（P1-A） | 两个适配器入口先清洗 | `TestJimengRequestConvertSanitizesRawNULBody` |
| 落盘 body 清洗拉回内存（P1-B） | 只含活动转义的落盘 body 不改写，保持介质与原文 | `TestSanitizeJSONRequestBodySkipsDiskRewriteWithoutRawNUL`、`TestCodexResponsesOpaqueReplayIngressKeepsDiskBodyWithLegalEscape`；含 raw NUL 仍清洗 `TestSanitizeJSONRequestBodyRewritesDiskBodyWithRawNUL` |
| 差分测试两侧共用快速路径（P2-A） | 参照改为直接 `push`，另加 1 字节 `feed` 与 32K 边界语料 | `TestJSONNULScannerFastPathMatchesPushReference`（注入删 `emit(data[:index])` 后该测试红） |
| 清洗错误回显内部路径且分类错（P2-B） | 413 / 507 / 400 分类，详情只写日志 | `TestDistributeMapsBodyStorageFailureWithoutLeakingPaths` |
| 改写发生在 Distribute 但 warn 只在 GetAndValidateRequest（P2-C） | warn 收进 `SanitizeAndLogJSONBody`，每请求一次 | `TestDistributeSanitizesNULRequestBodyBeforeChannelSelection`（断言下游看到清洗标记） |
| `count_tokens` 入口漏覆盖（Magpie P1） | 清洗下沉到 `GetAndValidateClaudeRequest` | `TestCountClaudeTokensSanitizesNULText`（去掉下沉后该测试红） |
| 缺省 Content-Type 的 JSON 不清洗（Magpie P2） | 首字节判定 `{`/`[`，显式非 JSON 类型不碰 | `TestSanitizeJSONRequestBodySniffsMissingContentType` |
| 回归矩阵缺口（Magpie 一.3） | 补 CJK / emoji / 普通转义不动、`/v1/messages`、`/v1/responses`、count_tokens、MJ 之外的适配路由 | `TestSanitizeJSONRequestBodyKeepsUnicodeAndOrdinaryEscapes` 等 |
| oversized body 由 400 变 413（P3-A） | 保留（与 controller 口径一致）并补测试与 CHANGELOG | `TestDistributeRejectsOversizedJSONBodyWith413` |
| 507 分支在真实链路不可达（P2-1） | 重写失败的非超限错误包成 `ErrRequiredDiskBodyStorageWrite`；ingress 侧把底层错误写日志 | `TestSanitizeJSONRequestBodyWrapsStorageFailureWithSentinel`、`TestDistributeMapsBodyStorageFailureWithoutLeakingPaths` |
| ingress raw NUL 大 body 重写落内存（P2-2） | `rewriteDiskBackedNULBody`：独立 FD 读原文、先关旧 storage 释放预占、required-disk 重写，保持落盘介质 | `TestSanitizeJSONRequestBodyRewritesDiskBodyWithRawNUL`（断言 `IsDisk()`）；32MB 落盘 body 实测 total alloc 约 1 倍 body、堆增量约 1MB |
| warn 去重与文案无测试（P3-1） | 补捕获 `gin.DefaultErrorWriter` 的用例，断言 1 条且含字面 `\u0000` | `TestSanitizeAndLogJSONBodyWarnsOncePerRequest`（去掉去重判断后该测试红） |
| kling 适配器清洗无测试（P3-2） | 补用例 | `TestKlingRequestConvertSanitizesRawNULBody` |
| 缺省 Content-Type 前看窗口只有 64B（P3-3） | 窗口扩到 4 KiB 且逐个空白跳过 | `TestSanitizeJSONRequestBodySniffsMissingContentType` |
| 注释与文档口径（P3-4/P3-5/P3-6） | 修正注释、CR §6 与 CHANGELOG（落盘介质、盘缓存条件、768MB 规模），ingress 失败补日志 | 文档核对 |

## 5. 验证记录

采样时间 2026-12-28 00:5x（本机，工作树 `/private/tmp/new-api-nul-final.KKpo9H`）。

| 命令 | 退出码 | 结果 |
| --- | --- | --- |
| `go test ./common ./middleware ./relay ./relay/helper ./controller -count=1` | 0 | 全部 ok |
| `go vet ./common ./constant ./relay/helper ./middleware ./controller ./relay` | 0 | 无输出 |
| `gofmt -l common constant relay middleware controller` | 0 | 无输出 |
| `go test ./relay -run TestClaudeRelayNULRequestBodyReachesUpstreamSanitized -v` | 0 | converted / passthrough 两子测试 PASS |
| `make verify-versioning` | 0 | 版本清单一致、CHANGELOG 结构有效、Unreleased 有条目 |
| `go test ./router -count=1` | 0 | ok |

故障注入（每次都还原，收尾 `git status --porcelain` 为空）：

1. 还原 `emit` 的 `sink == nil` 短路 -> `TestJSONNULDetectModeKeepsNoOutput` 红（`out=131088`）。
2. 还原 `rawNULs <= 0` 早退 -> `TestSanitizeJSONRequestBodyAllowsActiveEscapeAboveDefaultMax` 红。
3. `feed` 快速路径去掉 `emit(data[:index])` -> 差分测试红（`aaa` + 反斜杠输入）。
4. 删 `Distribute` 的清洗调用 -> `TestDistributeSanitizesNULRequestBodyBeforeChannelSelection` 全红。
5. 中性化 ingress 清洗调用（保序不改位置）-> `TestCodexResponsesOpaqueReplayIngressSanitizesRawNULBeforeMetadataScan` 两子测试红在 `invalid Responses opaque replay request body`。
6. 去掉 `GetAndValidateClaudeRequest` 的清洗下沉 -> `TestCountClaudeTokensSanitizesNULText` 红（400）。
7. 去掉 warn 去重判断 -> `TestSanitizeAndLogJSONBodyWarnsOncePerRequest` 红（3 条 warn）。
8. 恢复「非超限错误不包哨兵」-> `TestSanitizeJSONRequestBodyWrapsStorageFailureWithSentinel` 红。

## 6. 保留项与未覆盖

- 真实上游未测：Claude / OpenAI 对 U+FFFD 与对 NUL 的接受度未做线上验证，只验证到
  httptest 上游收到的字节；启用前建议在隔离栈跑一次真实渠道回放。
- 落盘 body 的改写保持落盘介质，不再进内存（`rewriteDiskBackedNULBody`）。内存
  body 的最坏放大是 3 倍（整份 body 都是 raw NUL 时 1 字节变 3 字节），受入口
  `defaultRequestBodyMaxBytes`（128MB）约束，即单请求最坏约 384MB。落盘重写按
  `GetDiskCacheMaxSizeBytes()` 做容量判定，容量不够时按 507 失败，不会绕过限额。
- 缺省 Content-Type 的 JSON 判定只看前 4 KiB 空白之后的首字节；前导空白超过 4 KiB
  时按非 JSON 处理（不清洗）。
- 只含活动 `\u0000` 的落盘 body 不改写，因此这类 body 的 NUL 文本会原样送到上游；
  与内存 body 行为不同，是有意的取舍（见 §2）。
- `ProbeTopLevelStringFields` / `ScanResponsesRequestMetadata` 对控制字符的严格性
  保持不变：它由差分矩阵与「探测必须与结构化解码同口径」的测试钉住，本补丁选择
  在它们之前清洗，而不是放宽扫描器。
- `controller.Relay` 之外还有 `UnmarshalBodyReusable` 直接读 body 的入口（如
  `controller/search_native.go`、playground 的 `OpenAIDatasets`），未纳入本补丁范围。

## 7. 可复用经验

- 「在解码前修一下就行」是错的直觉：网关里 body 的第一次读取往往在选渠探测或
  ingress 扫描，清洗点必须挂在**最早的那个读点**之前，否则整条修复线上不生效。
  验证方式是走真实中间件（`router.Use(... Distribute())`）而不是直接调下游函数。
- 检测模式与清洗模式共用状态机时，检测模式不能顺手把输出写进缓冲——它跑在
  每个请求上，一份 body 大小的常驻拷贝就是全量放大（本轮实测 33.6MB body 多
  201MB 分配，短路后 0.1MB）。
- 「快速路径 vs 逐字节」差分测试必须让参照路径绕开被测的快速分支，否则两侧一起
  错、注入抓不住（本轮第 4 轮评审就是这么发现的）。
- 兼容清洗要保住入口已有的限额判定与 body 介质，否则修一个 400 会顺手造出 413
  或者一次内存放大。
