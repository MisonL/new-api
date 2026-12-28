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
- 入口：`relay/helper.SanitizeAndLogJSONBody` 是主调用点，幂等（上下文标记
  `request_body_nul_scan_complete`），warn 每请求最多一条。挂在
  `middleware.Distribute`、`CodexResponsesOpaqueReplayIngress`、
  `KlingRequestConvert` / `JimengRequestConvert`、`GetAndValidateRequest` 与
  `GetAndValidateClaudeRequest`（后者覆盖不经 Distribute 的
  `/v1/messages/count_tokens`）。另有第二个严格 JSON 读点
  `CodexLocalCompactionIngressReduction`：它注册在 ingress **之前**，>32 MiB 的本地
  compaction body 会先被它自己的解析器读（控制字符直接报错），所以清洗包在喂给缩减的
  流上（`common.NewJSONNULSanitizingStream` + `Changed()` 记 warn），不复用
  `KeyBodyStorage`——缩减结果才是新 body。
- body 介质：落盘 body 含 NUL 文本（raw 或活动转义）一律流式重写，介质保持落盘，
  不把数百 MB 回放体拉回内存（第 13 轮修正：此前「只含活动转义就不改写」会让解码后的
  U+0000 原样送到上游，长 Claude Code 会话更易命中）。上限取
  `max(configuredMax, size + 2*rawNULs)`；清洗后的**输出长度**恒为 `size + 2*rawNULs`
  （最坏 3 倍，仅当 body 含 raw NUL），`max(...)` 只是 storage 的上界，不是输出长度。
- 落盘重写沿用配置的磁盘缓存配额，不因本次清洗抬高 `MaxDiskBytes`；留白与 Codex
  opaque replay 入口一致取 128 MiB（`jsonNULRewriteMinFreeBytes`）。清洗后超出配额
  时按容量不足失败，入口回 507。只含活动转义的落盘 body 现在同样要重写（等长），
  因此也需要「body 大小 + 128 MiB 留白」的余量，余量不足同样 507。
- 内存 body 的清洗输出有明确内存上限（`jsonNULSanitizedMemoryCeilingBytes` =
  `defaultRequestBodyMaxBytes`，默认 128 MiB）：输出不超上限时按已知长度一次分配物化，超过
  上限时按 required-disk 流式落盘（不看磁盘缓存开关，与 Codex opaque replay 入口同口径），
  落盘容量/预留不足按 507 失败，不退回内存物化。第 17 轮补：此前磁盘缓存关闭（即默认部署，
  `DiskCacheConfig.Enabled=false`）时「跨阈值流式写盘」分支根本不触发，128 MiB 全 raw NUL 的
  body 会让「原 body + 384 MiB 输出」同时驻留堆上，峰值约 4 倍限额。
- 缺省 Content-Type 时按跳过前导空白后的首字节（`{` / `[`）判定 JSON，前导空白不设
  上限：一直读到第一个非空白字节或 EOF（纯空白按非 JSON 处理，不置扫描完成标记，
  后续入口还会再判一次）。判定只决定是否清洗，不改写 body。
- 存储故障统一走 `common.IsRequestBodyStorageError`（required-disk 三哨兵 +
  `ErrRequestBodyStorageUnavailable`）；已缓存 storage 的 Seek / 读回失败由
  `GetRequestBody` 与 `UnmarshalBodyReusable` 包上 `ErrRequestBodyStorageUnavailable`。
  `Distribute`、`CountClaudeTokens`、`controller.Relay`（`GetAndValidateRequest` 与两处
  `GetBodyStorage`）都按 507 + 固定文案返回，错误原文只进日志。

## 3. 评审轮次台账

| 轮次 | 被评稿 | 评审者 | 结论 |
| --- | --- | --- | --- |
| 1 | `24a1622a0` | 外部评审（Magpie 提案吸收） | P1 漏清洗、P1 合法 prompt 被改写、P2 边界 |
| 2 | `bee0cd1bb` + `b7efbe609` | 同轮修 | 单状态机统一检测与清洗；补到上游的隔离链路测试 |
| 3 | `b7efbe609` | 独立评审 subagent | P1 清洗挂在 Distribute 之后、P1 预扫描累积整份 body、P1 落盘 body 拉回内存、P2 上限新增 413、P2 转义改写、P3 若干 |
| 4 | `4d9bd026c` | 同上（delta 复评） | 主路径与内存/上限已确认修好；残留 P1 Responses ingress 与 jimeng、P1 落盘副本、P2 差分测试不成立、P2 错误分类与路径回显、P2 warn 覆盖、P3 若干 |
| 5 | `773a7a8e2` | 同上（delta 复评） | P0/P1 清零；P2-1 507 分支真实链路不可达、P2-2 ingress raw NUL 大 body 内存放大、P3 6 条 |
| 6 | `32665c367` | 同上（delta 复评，区间 `773a7a8e2..32665c367`） | P0/P1 无；P2-A 落盘重写配额口径与文档不符、P2-B 上轮两条钉被删、P3 6 条 |
| 7 | `f16132066` | 同上（delta 复评，区间 `32665c367..f16132066`） | P0/P1 无；第 6 轮 P2-A、P2-B、P3-1..6 全部「成立并已修」（7 次注入复核，含 128 MiB 留白实测）；新发现 P3：配额用例隐含要求缓存卷可用 ≥128 MiB |
| 7b | `f16132066` | CodeRabbit CLI（`--agent --base-commit 510ec4ba8 --fresh --committed`） | 退出码 0、`outcome: completed`、findings 5、reviewedFiles 15/15：3 major、1 minor、1 trivial |
| 8 | `dc6bd5cbe` | 同上（delta 复评，独立检出） | P0/P1/P2 无，可合并；P3 6 条（注释矛盾、补删顺序无钉、判定游标复位无钉、§4 两处措辞与 §3 旧句、CI 措辞、接缝并行注意） |
| 9 | `a48f75619` | 同上（delta 复核，独立检出） | P0/P1/P2 清零，可合并；P3 清 5 条，余 1 条：§6 的 CI 措辞与仓库事实有出入（`desktop-build.yml` 在 Windows/macOS 上跑桌面模块测试） |
| 10 | `afb96f59d` 前后 | 同上 | §6 CI 措辞按仓库事实改写（纯文档） |
| 11 | `afb96f59d` | 两名全新独立评审（lane A 正确性/安全/测试，lane B 性能/资源/兼容/文档口径），各自独立检出 | lane A：P0 0 / P1 0 / P2 2 / P3 7；lane B：P0 0 / P1 1 / P2 2 / P3 5。两路独立命中同一处入口遗漏（>32 MiB 本地 compaction 在清洗之前），lane A 另以 117,649 条穷举 + 200,000 条随机串独立差分验证状态机与参考实现逐字节一致 |
| 11c | `afb96f59d` | CodeRabbit CLI（`--agent --base-commit 510ec4ba8 --fresh --committed`） | 退出码 0、`outcome: completed`、findings 2、reviewedFiles 15/15：反斜杠输出缓冲（不成立，`feed` 每块 flush）、适配器 body 归属（真问题但基线就有） |
| 12 | `661ad7941c14d27a9c63adc3c80b70778b894eb5` | lane A 复评该冻结提交（基线 `afb96f59d`），lane B 两次被 API 错误中断 | lane A：第 11 轮 9 条里 8 条已过时（含两条 P2），P0/P1/P2 清零，新报 5 条 P3 + 1 条第 11 轮残留 P3；六包 `-count=1`、各包 `-shuffle=on`、`-race ./common`、`go vet`、`gofmt`、`make verify-versioning` 由 lane A 独立跑过，退出码全 0；16 次故障注入（7 红 5 绿，绿的那几条即新 P3 依据）。lane B 中断两次（`unexpected EOF`），按规则不再续第三轮，改派新评审者（第 13 轮） |
| 13 | `001af90e6061545e307b2ea0c14d390cef86a4b8` | 用户直接报出的 P1 + lane A 第 12 轮 P3 的处理；lane A 复评该提交，新评审 lane C 并行补 torn 维度 | lane A：第 12 轮 6 条 P3 全部已过时（另发现 sizeHint 无测试钉），新报 P2 1 条（落盘活动转义 507 触发面扩大 + 文档未跟进）、P3 3 条（CR §6 旧口径残留、relay 新用例 `@BS@` 占位符死断言、sizeHint 修正无钉） |
| 14 | `57e0b0cca2cc029d07ae9730c412adf07c0eab7c` | 用户第二组边界（sniff 窗口、Responses WS、controller.Relay 映射）+ lane A 第 13 轮 P2/P3 的处理；lane A 复评该提交 | lane A：第 13 轮 1 P2 + 3 P3 全部已过时；新报 P3 3 条（新哨兵与两处 Relay 507 分支无钉、注入 37 不复现；sniff 注入声明只对一条用例成立；§6 空白读放大措辞低估） |
| 14c | `001af90e6061545e307b2ea0c14d390cef86a4b8` | 新评审 lane C（opus，换模型；性能/资源/兼容/文档维度），独立检出 | P0 0 / P1 0 / P2 2 / P3 8（4 次故障注入全部按预期红）；对第 13 轮之前的提交审，部分与第 14 轮重叠 |
| 15 | `4f535b160f47d560d29287049c003fcc921e7561` | lane C 第 14c 轮 2 P2 + 8 P3 的处理 | 见 §4 第 15 轮表 |
| 16 | `a465f668e988d123a536c6d4ac46b8f96556e901` | lane A 第 14 轮 P3 的处理；lane A、lane C 各自 delta 复评该提交 | lane A：第 14 轮 3 条 P3 全部已过时、注入声明更正成立，P0/P1/P2 清零，新报 P3 6 条（opaque 守卫注释不实、触发扫描注释机制不准、测试注释残留 `IndexAny`、site2 用例未固定失败位置、`UnmarshalBodyReusable` 4 处哨兵包装无钉、§3 台账重复行）。lane C：第 14c 轮 10 条里 9 条已过时，第 15 轮对 P3-2 的修复方式**新引入 P1 1 条**（触发扫描在每个 32 KiB 块内二次方，稠密转义 body 实测慢到 280ms/MiB），另报 P3 3 条（`nulBodyStorageFailure` 双包装归因、§3 台账、site2 magic 数）；lane C 判定 P0~P3 未清零 |
| 17 | `dc9194c2c4594584042fb69323114db7744b3663` | 用户转述的补充复核 P2（内存高峰放大）+ lane C 第 16 轮 P1/P3 + lane A 第 16 轮 P3 的处理 | 见 §4 第 17 轮表；复评结果见第 18 行（lane C 与 lane A 各自 delta） |
| 18 | `0d7fb3957d1f0402090b51a93ccd051a20ed3789` | lane C 第 17 轮（对 `dc9194c2c`，基线 `a465f668e`）与 lane A 第 17 轮（同区间，独立检出 `/tmp/nul-d17-a`）两份 delta 复评的处理，另含我对第 17 轮 race 证据的自查 | lane C：P2 1 + P3 4；lane A：P2 1 + P3 4，两路独立命中同一处（CPU 线性用例在 `-race` 下必红、且第 17 轮的 race 记录没真正跑到它——lane A 还给出前缀矩阵证明 `...ForNUL` 选不中旧名）。lane A 判定第 16 轮六条 P3 全部已过时（逐条注入 J1–J7 复核）、三处主改动无语义缺陷。见 §4 第 18 轮表与 §5 第 18 轮门禁；复评见第 19 行 |
| 19 | `0d7fb3957d1f0402090b51a93ccd051a20ed3789` | lane A delta 复评（基线 `dc9194c2c`，独立检出 `/tmp/nul-d18-a`） | 第 17 轮 5 条：P2-1、P3-1、P3-2、P3-4 已过时（逐条独立复核，非采信记录），P3-3 泄漏部分已修但派生 2 条新 P3；本轮新报 P0 0 / P1 0 / P2 0 / P3 2，另两条非定级备注（§4 race 指针、§5 vet 集合）。lane A 支持 `unix && !race` 与「沿用 `disk_cache_max_size_mb`」两个取舍，并给出两条跟进项。见 §4 第 19 轮表 |
| 20 | `c45f3bc622ca86913f6d885d03bb50530af99097` | lane A 第 20 轮 delta 复评（基线 `0d7fb3957`，独立检出 `/tmp/nul-d20-a`） | 第 19 轮两条 P3 均已过时（删收尾→两条红且红因正确；§6 三条用例名单、1 MiB 下限、常量口径逐条核对一致）。本轮新报 P0/P1/P2 0、P3 3：§6 的 `jsonNULRewriteMinFreeBytes` 行号错指（`:346`→`:342`，源头是 lane A 自己第 19 轮的错号）、泄漏 helper 对目录缺失会假红、§3/§5 收尾登记未更新。见 §5 第 19–20 轮小节 |
| 21 | `0ad0d8059f2dd13e50f6a47eb071e4815977d3b0` | lane A 第 21 轮确认（基线 `c45f3bc62`，独立检出 `/tmp/nul-d21-a`） | 第 20 轮三条 P3 判定：行号已修正命中、helper 分支经双探针证明生效且未削弱泄漏钉、§3/§5 主体到位但有一行证据挂错小节。新报 P3 1（该行），修掉即可合并；另两条非定级备注（本轮提交号需登记、跟进项建议挂工单号）。全量 `-race ./common`、六包、乱序四种子、vet/gofmt/verify-versioning 均退出码 0 |

CodeRabbit CLI：第 6 轮收口时额度为 0（`coderabbit --usage` 显示 `Remaining 0 of 3`，滚动
1 小时窗口），当时按规则记为未覆盖；第 7 轮前额度回满 3/3，已在 `f16132066` 上补跑
（第 7b 行），结论与处理见 §4 第 8 轮。

## 4. 本轮修的内容与证据

| 发现 | 处理 | 钉住它的测试 |
| --- | --- | --- |
| Responses ingress 在 Distribute 之前 400（P1-A） | 清洗前移到 `CodexResponsesOpaqueReplayIngress` 的 metadata 扫描之前 | `TestCodexResponsesOpaqueReplayIngressSanitizesRawNULBeforeMetadataScan`（direct compact、ordinary Codex turn） |
| kling / jimeng 适配器早于 Distribute 读 body（P1-A） | 两个适配器入口先清洗 | `TestJimengRequestConvertSanitizesRawNULBody` |
| 落盘 body 清洗拉回内存（P1-B） | 落盘分支走 `rewriteDiskBackedNULBody` 流式重写、保持落盘介质（第 13 轮起不再按「是否含 raw NUL」跳过活动转义 body，见末尾第 13 轮表） | `TestSanitizeJSONRequestBodyRewritesDiskBodyWithRawNUL`、`TestSanitizeJSONRequestBodyRewritesRealDiskBody` |
| 差分测试两侧共用快速路径（P2-A） | 参照改为直接 `push`，另加 1 字节 `feed` 与 32K 边界语料 | `TestJSONNULScannerFastPathMatchesPushReference`（注入删 `emit(data[:index])` 后该测试红） |
| 清洗错误回显内部路径且分类错（P2-B） | 413 / 507 / 400 分类，详情只写日志 | `TestDistributeMapsBodyStorageFailureWithoutLeakingPaths` |
| 改写发生在 Distribute 但 warn 只在 GetAndValidateRequest（P2-C） | warn 收进 `SanitizeAndLogJSONBody`，每请求一次 | `TestDistributeSanitizesNULRequestBodyBeforeChannelSelection`（断言下游看到清洗标记） |
| `count_tokens` 入口漏覆盖（Magpie P1） | 清洗下沉到 `GetAndValidateClaudeRequest` | `TestCountClaudeTokensSanitizesNULText`（去掉下沉后该测试红） |
| 缺省 Content-Type 的 JSON 不清洗（Magpie P2） | 首字节判定 `{`/`[`，显式非 JSON 类型不碰 | `TestSanitizeJSONRequestBodySniffsMissingContentType` |
| 回归矩阵缺口（Magpie 一.3） | 补 CJK / emoji / 普通转义不动、`/v1/messages`、`/v1/responses`、count_tokens、MJ 之外的适配路由 | `TestSanitizeJSONRequestBodyKeepsUnicodeAndOrdinaryEscapes` 等 |
| oversized body 由 400 变 413（P3-A） | 保留（与 controller 口径一致）并补测试与 CHANGELOG | `TestDistributeRejectsOversizedJSONBodyWith413` |
| 507 分支在真实链路不可达（P2-1） | 重写失败的非超限错误包成 `ErrRequiredDiskBodyStorageWrite`；ingress 侧把底层错误写日志 | `TestSanitizeJSONRequestBodyWrapsStorageFailureWithSentinel`、`TestDistributeMapsBodyStorageFailureWithoutLeakingPaths` |
| ingress raw NUL 大 body 重写落内存（P2-2） | `rewriteDiskBackedNULBody`：独立 FD 读原文、先关旧 storage 释放预占、required-disk 重写，保持落盘介质 | `TestSanitizeJSONRequestBodyRewritesDiskBodyWithRawNUL` 与 `TestSanitizeJSONRequestBodyRewritesRealDiskBody`（均断言 `IsDisk()`）；33,554,416 字节落盘 body 在第 7 轮代码上实测累计分配 34,050,064（约 1.01 倍 body），强制 GC 后常驻堆增量为负（清洗结果不留存在内存） |
| warn 去重与文案无测试（P3-1） | 补捕获 `gin.DefaultErrorWriter` 的用例，断言 1 条且含字面 `\u0000` | `TestSanitizeAndLogJSONBodyWarnsOncePerRequest`（去掉去重判断后该测试红） |
| kling 适配器清洗无测试（P3-2） | 补用例 | `TestKlingRequestConvertSanitizesRawNULBody` |
| 缺省 Content-Type 前看窗口只有 64B（P3-3） | 窗口扩到 4 KiB 且逐个空白跳过 | `TestSanitizeJSONRequestBodySniffsMissingContentType`；窗口本身由 `TestSanitizeJSONRequestBodySniffWindowCoversLeadingWhitespace` 钉住（第 7 轮补，注入回 64 后该测试红） |
| 注释与文档口径（P3-4/P3-5/P3-6） | 修正注释、CR §6 与 CHANGELOG（落盘介质、盘缓存条件、768MB 规模），ingress 失败补日志 | 文档核对 |

第 7 轮（针对第 6 轮复评的 delta）：

| 发现 | 处理 | 钉住它的测试 |
| --- | --- | --- |
| 落盘重写配额被抬高、留白为 0，与 §6 口径相反（P2-A） | `MaxDiskBytes` 直接取 `GetDiskCacheMaxSizeBytes()`（去掉 `max(cap, sanitizedSize)` 抬升），`MinFreeBytes` 取 128 MiB | `TestSanitizeJSONRequestBodyDiskRewriteRespectsDiskCacheQuota`（恢复抬升后该测试红） |
| 上轮两条钉被删且未记录（P2-B） | 恢复 `TestJSONNULScannerFinishKeepsUnclosedEscapePrefix` 与 `TestSanitizeJSONRequestBodyAllowsActiveEscapeAboveDefaultMax`（绝对断言，差分测试抓不到丢尾字节） | 同名两条测试（删 `finish` 的 `emitBackslashes` 后前者红） |
| 落盘重写的介质保持只有 fake storage 覆盖（P2-2 残留） | 补真实 `diskStorage` 用例，顺带钉住「独立 FD 在 unlink 后仍可读」与「旧缓存文件已删除」 | `TestSanitizeJSONRequestBodyRewritesRealDiskBody` |
| 除重写外的存储错误仍归 400（P3-1） | `nulBodyStorageFailure` 统一标注已缓存 body 的存储故障；第一次 `GetBodyStorage` 仍在读客户端正文，保持 400 并写明 | `TestSanitizeJSONRequestBodyWrapsStorageFailureWithSentinel` |
| 客户端取消被包成 507（P3-2） | `context.Canceled` / `DeadlineExceeded` 不标注为存储故障 | `TestSanitizeJSONRequestBodyKeepsContextCancellationOutOfStorageSentinel`（去掉该短路后红） |
| 重写失败后 body 不可复用（P3-3） | 落盘重写失败即标记 `request_body_nul_scan_complete`，后续入口不再重跑清洗 | 同上测试的第二段断言 |
| 测试假件里的死代码与 `Bytes()` 返回 `(nil, nil)`（P3-5） | 删除 `if false` 分支，`Bytes()` 改为显式报错，假件支持 `failErr` 与 `disk` | 代码核对 |
| 包装用 `%v` 丢掉内层哨兵身份（P3-6） | 改 `fmt.Errorf("%w: %w", ...)`，已是哨兵或超限的错误直接透传 | 同上测试断言内层原因仍可按 `ErrRequiredDiskBodyStorage*` 分类 |

第 8 轮（CodeRabbit 云端评审 + 第 7 轮复评的 P3）：

| 发现 | 处理 | 钉住它的测试 |
| --- | --- | --- |
| Windows 上 reader 仍打开时 `Close` 的 `os.Remove` 会失败（CodeRabbit major） | Go 1.27.5 `syscall/syscall_windows.go:395` 的 sharemode 只有 READ\|WRITE、不含 `FILE_SHARE_DELETE`，属实。记下原路径，reader 关闭后经 `removeBodyCachePath` 补删一次（POSIX 上是 ENOENT 空操作） | `TestRewriteDiskBodyRemovesOriginalCachePath`（接缝断言补删按原路径发生；去掉补删调用即红）。POSIX 上无法用「删掉补删就变红」证明，删掉后其余用例全绿，故加接缝 |
| 缺省 Content-Type 判定的缓存读失败被当成「非 JSON」静默跳过（CodeRabbit minor） | `bodyStorageLooksLikeJSON` 改为返回 `(bool, error)`，真实读错按存储哨兵上抛（507），只把 EOF/纯空白当非 JSON | `TestSanitizeJSONRequestBodySniffStorageFailureIsNotSilent`（吞掉读错即红） |
| ingress 清洗失败时是否泄漏落盘文件/句柄（CodeRabbit major） | 核实不泄漏：`router/relay-router.go:16` 是引擎级 `router.Use(BodyStorageCleanup())`，`router/api-router.go:20` 是 `/api` 分组级 `apiRouter.Use(...)`，ingress（`relay-router.go:96/192`）与 kling/jimeng（`video-router.go:36/47`）都挂在各自 `Use` 之后，abort 不跳过外层中间件（第 8 轮复核时把测试里的注册顺序改成了与生产一致） | `TestCodexResponsesOpaqueReplayIngressAbandonCleansDiskBody`（cleanup 在 ingress 之前注册；取消上下文让 ingress 的 spool 读循环首轮即返回 context.Canceled，按 400 abort，断言缓存目录无残留且非 507）、`TestCodexResponsesOpaqueReplayIngressSanitizesRawNULBeforeMetadataScan` 末尾的缓存目录为空断言（去掉 `BodyStorageCleanup` 即红） |
| `SanitizeAndLogJSONBody` 是否会把 multipart 图片里的 raw NUL 当 JSON 改写（CodeRabbit major） | 核实不成立：显式 multipart 的 Content-Type 前缀检查直接跳过；缺省 Content-Type 时按首个非空白字节判定，PNG 首字节 0x89 不命中 | `TestSanitizeJSONRequestBodySkipsBinaryBodyWithoutContentType`（把判定改真即红） |
| 缺一条直接调 `GetAndValidateClaudeRequest` 的回归（CodeRabbit trivial） | 补直接入口用例，脱离 `GetAndValidateRequest` 的委派关系 | `TestGetAndValidateClaudeRequestDirectSanitizesNULText` |
| 配额用例隐含要求可用空间 ≥128 MiB（第 7 轮复评 P3） | 断言改为接受容量不足或预留不足（两者入口都归 507），并排除被误归 413 | `TestSanitizeJSONRequestBodyDiskRewriteRespectsDiskCacheQuota` |

第 9 轮（针对第 8 轮复评的 6 条 P3）：

| 发现 | 处理 | 钉住它的测试 |
| --- | --- | --- |
| 函数注释与行内注释对 Windows 的说明矛盾（P3-1） | 改为「POSIX 靠 unlink；Windows 早删会失败，reader 关闭后补删」 | 文档核对 |
| 补删顺序（在 reader 关闭之后）无测试（P3-2） | 新增 `closeBodyStorageReader` 接缝，用例按事件序断言先关 reader 再补删 | `TestRewriteDiskBodyRemovesOriginalCachePath`（把补删挪到关闭前即红） |
| 缺省 CT 判定的游标复位无测试（P3-3） | 补直接调用判定函数、随后 `io.ReadAll` 的用例 | `TestBodyStorageLooksLikeJSONRestoresCursor`（去掉 defer 复位即红） |
| §4 措辞（api-router 是组级；abort 用例注册顺序与生产相反）与 §3 旧句（P3-4） | 更正 §4 措辞、§3 补记 7b/8 行并删掉过时的「未跑」段；abort 用例的 cleanup 改到 ingress 之前 | 文档核对 + 用例顺序改后通过 |
| 「CI 只在 ubuntu-latest」措辞（P3-5） | §6 按仓库事实改写：根模块 Go 测试作业都在 ubuntu-latest；`desktop-build.yml` 在 windows-2022 / macos-15-intel 上跑 `desktop/mygo-app` 独立模块的 vet/test（`paths` 含 `**/*.go`，本补丁会触发），覆盖不到 `common`/`middleware`；`release.yml` 的 windows-latest 只构建 | 文档核对（第 9 轮复评指出首版措辞漏了 desktop-build 的两个 OS） |
| `removeBodyCachePath` 是包级可变接缝（P3-6） | 注释写明两个接缝只给测试改写、相关用例不得并行 | 代码注释 |

第 12 轮（第 11 轮两路评审 + CodeRabbit 复跑的处理）：

| 发现 | 处理 | 钉住它的测试 / 实测 |
| --- | --- | --- |
| >32 MiB 本地 compaction body 含 raw NUL 仍 400，缩减层跑在清洗之前（lane A P2-1 / lane B P1-1） | `CodexLocalCompactionIngressReduction` 用 `common.NewJSONNULSanitizingStream` 包住喂给缩减器的流；改写过就置 `NULSanitized` 并走 `helper.LogJSONBodyNULWarn`，不置扫描完成标记（缩减结果是新 body，后续入口还要再扫一遍） | `TestCodexLocalCompactionReductionSanitizesOversizedRawNULBody`（33 MiB body、一个 raw NUL，按生产中间件顺序挂链；去掉流包装即红，实测 2.4s） |
| 内存 body 清洗的分配放大无界（两路 P2） | 内存分支不再经 `CreateBodyStorageFromReader`+中间 `bytes.Buffer`：`sanitizeMemoryBodyToStorage` 按已知清洗后长度一次分配、状态机直接写入；顺带复用清洗reader的 32 KiB 块、预扫描缓冲按 body 大小取下限（至少 4 KiB） | 32 MiB 全 raw NUL 实测：总分配 470,224,984（14.0 倍输入）-> 235,352,392（7.0 倍），其中含首次把请求体落成 storage；清洗输出恒为 100,663,310（3.0 倍） |
| 每请求固定 32 KiB 预扫描分配（lane B P2-1） | `scanJSONBodyForNUL(source, sizeHint)` 按 body 大小取块上限 | 4 KiB body 的 `SanitizeJSONRequestBody` 实测约 15 KB/请求（含 httptest 上下文），此前固定 32 KiB 缓冲 |
| `count_tokens` 把缓存存储故障归 400 且回显缓存路径（lane A P3-1） | `common.IsRequestBodyStorageError` 统一谓词，`CountClaudeTokens` 按 507 + 固定文案、详情只进日志；`Distribute` 改用同一谓词 | `TestCountClaudeTokensMapsBodyStorageFailureTo507`（去掉映射即 400） |
| 顶层 `GetAndValidateRequest` 的清洗没有用例（lane A P3-2） | 补 OpenAI 格式直调用例 | `TestGetAndValidateRequestSanitizesRawNULForOpenAIFormat`（删掉顶层调用即红） |
| 预扫描后的 Seek 与无 NUL 的扫描完成标记无钉（lane A P3-3） | 补两条：共享游标 storage 无需清洗时下游仍读得到完整 body；无 NUL 也必须置扫描完成标记 | `TestSanitizeJSONRequestBodyLeavesSharedCursorStorageReadable`（删 Seek 即红）、`TestSanitizeJSONRequestBodyMarksScanCompleteWithoutNUL`（删标记即红） |
| `%w: %w` 的内层身份其实没被断言（lane A P3-4） | 断言改为同时要求 `ErrRequiredDiskBodyStorageWrite` 与内层原因 | `TestSanitizeJSONRequestBodyWrapsStorageFailureKeepsInnerIdentity`（改回 `%w: %v` 即红） |
| 已缓存 body 的 `GetBodyStorage` 失败被归 400（lane A P3-7） | 上下文已有 storage 时其失败按存储故障归类（507）；没有缓存时仍在读客户端正文，保持 400 | `TestDistributeMapsBodyStorageFailureWithoutLeakingPaths` 拆成三种情形：已缓存写失败 507、已缓存 Seek 失败 507、客户端正文读失败 400（去掉归类分支中间那条即红） |
| 改 body 后没同步 `Header["Content-Length"]`（lane B P3-4） | 与 Codex ingress 同口径，清洗成功后一并更新 | 代码核对 |
| 内存分支失败不置扫描完成标记、与落盘分支不同（lane B P3-5） | 保留差异并写明原因：内存分支的旧 storage 未被销毁，后续入口应当重试 | 代码注释 + §6 |
| CHANGELOG 把 `\u0000` 也说成此前 400、覆盖清单欠报（lane A P3-5 / lane B P3-3） | 改写首条：raw NUL 才是 400，`\u0000` 属语义变更；补上实际经 Distribute 覆盖的路由（embeddings / rerank / images / audio / moderations / Gemini）与 >32 MiB compaction 入口；并注明清洗不保证结果一定合法 | 文档核对 + lane B 的兼容矩阵探针 |
| abort 用例其实停在 spool、没走到清洗中断（lane A P3-6） | 更正用例注释与 §4 描述：它钉的是「abort 之后 `BodyStorageCleanup` 回收缓存」；清洗中断时的取消归类由 `TestSanitizeJSONRequestBodyKeepsContextCancellationOutOfStorageSentinel` 单独钉 | 文档核对 |
| CodeRabbit「限制连续反斜杠的输出缓冲」 | 不成立：`feed` 末尾 `flush()`，`s.out` 每 32 KiB 块清空；反斜杠用计数器 + 16 字节常量分片，不按输入长度累积 | 代码核对 |
| CodeRabbit「适配器改写后 body 归属」 | 真问题但基线就有，见 §6 的既有缺陷条目 | `510ec4ba8` 与 `afb96f59d` 两侧同一条探针结果一致 |

第 13 轮（用户报出的 P1 + lane A 第 12 轮 P3）：

| 发现 | 处理 | 钉住它的测试 / 实测 |
| --- | --- | --- |
| 落盘 body 只含活动转义时跳过重写（`common/json_body_text.go` 的 `rawNULs == 0 && storage.IsDisk()` 早退），解码后仍是 U+0000，Anthropic / TokenRouter 一类上游报 `Prompt text cannot contain a NUL`；长 Claude Code 会话更容易落成磁盘 storage，故按 P1 计 | 删掉该早退：落盘 body 只要含 NUL 文本（raw 或活动转义）就流式重写，介质仍是磁盘，转义替换等长；`CodexResponsesOpaqueReplayIngress` 的注释同口径改写 | `TestSanitizeJSONRequestBodyRewritesDiskBodyWithLegalEscape`（真实 `diskStorage`：仍是落盘、长度不变、`\u0000` 消失、出现 `\ufffd`、解码结果为 U+FFFD、旧缓存文件已删、二次调用幂等）、`TestCodexResponsesOpaqueReplayIngressRewritesDiskBodyWithLegalEscape`（ingress 链路 + 下游读体 + 缓存目录为空）、`TestClaudeRelayNULRequestBodyReachesUpstreamSanitizedFromDisk`（1 MiB 以上的磁盘 body 走真实 relay 到 httptest 上游，断上游收到的字节没有真 NUL 也没有活动转义、解码后 `system` 等于 U+FFFD 版本，converted / passthrough 两路）。恢复该早退后三条全红 |
| 内存分支第 12 轮改为整份物化，清洗输出跨过磁盘阈值时比上一稿更耗内存（lane A P3-2） | 内存分支先判 `IsDiskCacheEnabled() && sanitizedSize >= GetDiskCacheThresholdBytes() && IsDiskCacheAvailable(sanitizedSize)`，命中就走 `CreateBodyStorageFromReader` 流式写盘；未跨过阈值仍走一次分配物化 | `TestSanitizeJSONRequestBodyStreamsToDiskWhenOutputCrossesThreshold`（阈值 10 MiB、输入 5 MiB 全 raw NUL：输出 15 MiB 落成磁盘 storage，`TotalAlloc` 增量从物化的 3.1 倍输入降到 0.11 倍，断言上限 2 倍；把该分支短路掉即红） |
| `sanitizeMemoryBodyToStorage` 注释写「总分配降到约 3 倍」，与实测 7.0 倍和 §6 口径冲突（lane A P3-3） | 注释改为「总分配约 7 倍输入、GC 后常驻约 1 倍清洗输出（= 3 倍输入）」 | 文档核对 |
| `sizeHint == 0` 时预扫描仍分配 32 KiB（lane A P3-5） | 条件去掉 `sizeHint > 0`，让 0 也夹到 4 KiB 下限 | `TestSanitizeJSONRequestBodyStreamsToDiskWhenOutputCrossesThreshold` 与其余用例仍覆盖读取语义 |
| compaction 的 `Changed()` 分支没有任何测试钉（lane A P3-1） | 在超限 compaction 用例里补断言：下游必须看到 `request_body_nul_sanitized`，且 `gin.DefaultErrorWriter` 恰好一条 NUL warn | `TestCodexLocalCompactionReductionSanitizesOversizedRawNULBody`（删掉 `Changed()` 分支即红） |
| `count_tokens` 的「不回显」断言被 `MaskSensitiveInfo` 满足，回退成回显原文也照样过（lane A P3-4） | 改为断言固定文案出现，并同时断言 `/var/lib/` 前缀与底层错误原文都不出现 | `TestCountClaudeTokensMapsBodyStorageFailureTo507`（把固定文案换回 `err` 即红） |
| 用例注释与 §4 仍写「取消上下文让落盘重写在 ingress 中断」，实际停在 spool 读循环（lane A P3-6，第 11 轮残留） | 改写 `TestCodexResponsesOpaqueReplayIngressAbandonCleansDiskBody` 的注释与断言文案，并点名清洗阶段取消由 `TestSanitizeJSONRequestBodyKeepsContextCancellationOutOfStorageSentinel` 覆盖；§4 第 8 轮那行同步更正 | 文档核对 |

第 14 轮（用户第二组边界 + lane A 第 13 轮 P2/P3）：

| 发现 | 处理 | 钉住它的测试 / 实测 |
| --- | --- | --- |
| 缺省 Content-Type 的 JSON 判定只看前 4 KiB：前导空白超过 4 KiB 的 JSON 不清洗（用户 P2 绕过） | 判定改为一直读到第一个非空白字节或 EOF，不再设窗口；命中第一个非空白字节即返回，代价与后续预扫描同量级。纯空白 body 按非 JSON 处理，且不置扫描完成标记（后续入口可能面对被适配器换掉的 body） | `TestSanitizeJSONRequestBodySniffWindowCoversLeadingWhitespace` 改为 300 / 5000 / 200000 空白全清洗；新增 `TestSanitizeJSONRequestBodyWhitespaceOnlyBodyIsNotJSON`；把循环上限注回 4096 后 `...SniffWindowCoversLeadingWhitespace` 的 5000 / 200000 两子用例红（纯空白用例不看窗口，照样通过） |
| `controller.Relay` 自己把 body 存储错误映射 400，只有经 Distribute 的路径才 507（用户指出的直接调用边界） | 新增 `common.ErrRequestBodyStorageUnavailable` 并纳入 `IsRequestBodyStorageError`；`GetRequestBody` 的缓存 Seek 失败、`UnmarshalBodyReusable` 的 Seek / 读回失败都包上该哨兵；`controller.Relay` 的 `GetAndValidateRequest`、每通道 `GetBodyStorage`、任务路径 `GetBodyStorage` 三处按 507 + 固定文案（原文只进日志） | `TestRelayBodyPreparationFailureDoesNotRecordUsedChannel` 期望改 507；新增 `TestRelayMapsBodyStorageFailureTo507WithoutLeakingPath`（`failAfter: 0` 命中 `GetAndValidateRequest` 路径；断言 507、固定文案、不泄露底层错误）。去掉 site1 分类分支 -> 两条用例红（400）；哨兵包装与该分支的组合在第 16 轮补的用例里才有钉 |
| Responses WebSocket `/v1/responses` 未接入 HTTP body 清洗（用户指出的边界） | 核实为 fail-closed：`router/relay-router.go:77` 与 `:187` 两处 GET 都挂 `controller.RelayResponsesWebSocketNotSupported`，固定 501、不读 body，无需清洗；`/v1/realtime` WS 握手前走 `Distribute`（HTTP body 已清洗），升级后的帧不经本清洗 | 代码与既有 `TestResponsesWebSocketRoutesUseExplicitFailClosedHandler`；§6 记录 |
| 落盘活动转义 body 现在也要重写，配额/留白不足会从成功变 507（lane A P2-1） | 保留 507（不静默透传 NUL 文本，上游仍会拒），在 CHANGELOG 与 §6 写明触发条件与容量前置：缓存卷需容得下「body 大小 + 128 MiB 留白」，`MaxSizeMB` 需容下新增的那份 | 文档；§6 明确列为取舍 |
| CR §6 仍留着「只含活动转义不改写」的旧口径，与 §2 相反（lane A P3-1） | 删掉旧句，改写为现行口径与代价 | 文档核对 |
| relay 磁盘链路用例里 `require.NotContains(..., "@BS@u0000")` 是占位符残留、永真（lane A P3-2） | 改回 Go 源码里的 `"\\u0000"`（6 字符活动转义）；恢复早退注入时该用例本就红，现又真正断到上游字节 | 源码核对 |
| `sizeHint == 0` 夹到 4 KiB 的修正没有测试钉（lane A P3-3） | 新增 `TestScanJSONBodyForNULZeroSizeHintUsesMinimumChunk`，用记录读缓冲长度的 reader 断言 4096 | 把 `sizeHint > 0 &&` 注回即红（32768） |
| Codex opaque 回放中若 opaque 值内部含 `\u0000` 转义，字节级改写会进入回放（lane A 观察项） | §6 记下假设：opaque 值通常是 base64/JWE（不含反斜杠）不受影响；若是含转义的 JSON 对象，改写按 U+FFFD 语义生效（与内存 body 同口径） | 文档 |

第 15 轮（lane C 第 14c 轮发现的处理）：

| 发现 | 处理 | 钉住它的测试 / 实测 |
| --- | --- | --- |
| 清洗后内存 body 可到入口限额的 3 倍并留在内存，`jsonNULSanitizedMaxBytes` 注释说反（写「内存 body 再受入口 defaultRequestBodyMaxBytes 约束」），CHANGELOG 未写放大上界（lane C P2-1） | 保持 `max(configuredMax, size + 2*rawNULs)` 的设计（恰好等于限额的 body 不因清洗变 413，已有用例），把注释按实现改写，并在 CHANGELOG 写明最坏 3 倍、上限公式；lane C 实测：`MAX_REQUEST_BODY_MB=1` 时 1,048,570 字节全 raw NUL 输入得到 3,145,658 字节输出且通过；8 MiB 全 raw NUL 输出 25,165,850 字节、`TotalAlloc` 7.06 倍输入 | 文档 + `TestSanitizeJSONRequestBodyAllowsGrowthAtExactBodyLimit` |
| `jsonNULSanitizedMaxBytes` 注释与 CR §6 残留「落盘 body 的活动转义不做重写」旧说法（lane C P2-2） | 两处均改为现行口径（落盘 body 含 NUL 文本一律流式重写）；代码注释同步 | 文档核对 |
| CR §6 写 `defaultRequestBodyIngressMaxBytes` 在 `MaxRequestBodyMB` 未设时回退 32 MiB，与默认部署不符（lane C P3-1） | 改为：`initConstantEnv` 在 `MAX_REQUEST_BODY_MB` 未设时把常量设为 128，默认部署两道限额都是 128 MiB；只有显式设为 0/负数时 ingress 才回退 32 MiB。默认 128 MiB 部署下原 body 128 MiB + 最坏 384 MiB 输出，单请求内存峰值约 512 MiB | 文档 + `common/init.go:200`、`common/gin.go:51-65` 核对 |
| 预扫描热路径用 `bytes.IndexAny` 偏慢（lane C P3-2） | 换成两次 `bytes.IndexByte` 取较小下标（`jsonNULTriggerIndex`）；状态机语义不变，快路径差分用例仍覆盖。小 body 的 4 KiB 预扫描缓冲仍按次分配（未改栈/池缓冲），属已知小开销 | `TestJSONNULScannerFastPathMatchesPushReference`（把触发下标判断改错即红） |
| 缺省 Content-Type 注释说「后续同样会按 JSON 解码（getModelRequest 的 fallback 走 UnmarshalBodyReusable）」，实际 `UnmarshalBodyReusable` 对空 Content-Type 跳过解码（lane C P3-3） | 注释改为防御性判定口径：是否解码由各入口决定，缺省类型按首字节判定是否清洗 | 文档核对 |
| `sanitizeMemoryBodyToStorage` 注释说「不经中间 bytes.Buffer 的拷贝」，实际状态机每 32 KiB flush 一次有界拷贝（lane C P3-4） | 注释按实现改写 | 文档核对 |
| `HasOpaqueEncryptedContent` 跳过分支当前不可达（lane C P3-5） | 注释写明：只有「先扫 metadata 再清洗」的入口才走到，当前 ingress 是先清洗后扫描 | 文档核对 |
| compaction 的 32 MiB 缩减阈值与单 item 上限现在按清洗后字节计（lane C P3-6） | CHANGELOG 与 §6 写明：高 NUL 占比的 body 可能因清洗变长提前进入缩减，单 item 清洗后超 32 MiB 时报 413 `input item exceeds the allowed size` | 文档 + lane C 实测（11 MiB 全 raw NUL 的单 item → 清洗后 34,603,008 字节 → 413） |
| 三个 ingress 用例里 `BodyStorageCleanup` 注册在 ingress 之后，与生产顺序相反（lane C P3-7） | 三处改为先注册 `BodyStorageCleanup`，与 `router/relay-router.go:16` 的引擎级注册一致 | `go test ./middleware` 通过；abort 用例本就按生产顺序 |
| kling/jimeng 的清洗早于 TokenAuth（lane C P3-8） | §6 记录：未鉴权请求也会先读 body 进 storage，可能先拿到 413/507 而不是 401；只在 body 体积超限或存储故障时发生 | 文档 |

第 16 轮（lane A 第 14 轮 P3 的处理）：

| 发现 | 处理 | 钉住它的测试 / 实测 |
| --- | --- | --- |
| 新哨兵 `ErrRequestBodyStorageUnavailable` 与 `controller.Relay` 的通道循环、`RelayTask` 两处 507 分支没有测试钉，CR 声称的注入 37 不复现（lane A P3-1） | 补三条用例：`TestRelayMapsNonJSONCachedStorageFailureTo507`（`text/plain` 跳过清洗，缓存 storage 的 Seek 失败由 `GetRequestBody` 的包装承载，覆盖 site1；「唯一的真实路径」的说法在第 17 轮更正——`UnmarshalBodyReusable` 另有 4 处包装）；`TestRelayMapsChannelLoopBodyStorageFailureTo507`（`failAfter: 5`，清洗与解码通过后在通道循环 `GetBodyStorage` 失败，覆盖 site2）；`TestRelayTaskMapsBodyStorageFailureTo507`（`RelayTask` 的 `GetBodyStorage` 失败，覆盖 site3） | 去掉 `GetRequestBody` 的哨兵包装、去掉谓词里的哨兵项、或关掉 site2/site3 分类分支，新三条全红（507 变 400） |
| CR §4 「把循环上限注回 4096 后两条用例红」只对一条成立（lane A P3-2） | 改写为：`...SniffWindowCoversLeadingWhitespace` 的 5000 / 200000 两子用例红；纯空白用例不看窗口、照样通过 | 文档 + 注入 34 复核 |
| §6 「body 全是空白时相当于多一次全量读」低估（lane A P3-3） | 改为：判定不置扫描完成标记，纯空白 body 在 Distribute / GetAndValidateRequest（Claude 再加 GetAndValidateClaudeRequest）各读尽一次，最多 2–3 次，与 body 大小同阶 | 文档 |

第 17 轮（用户转述的补充复核 P2 + lane C 第 16 轮 P1/P3 + lane A 第 16 轮 P3）：

| 发现 | 处理 | 钉住它的测试 / 实测 |
| --- | --- | --- |
| 磁盘缓存默认关闭时，内存 body 的清洗输出仍整块物化：`MAX_REQUEST_BODY_MB=128` 下全 raw NUL 输入变 384 MiB 输出，且原 128 MiB storage 在关闭前与之同时存活，峰值约 4 倍限额（用户转述的补充复核 P2） | 内存分支加一条前置判定：清洗输出超过 `jsonNULSanitizedMemoryCeilingBytes`（= `defaultRequestBodyMaxBytes`）时走 `spoolSanitizedNULReader` 按 required-disk 流式落盘，不看磁盘缓存开关（与 Codex opaque ingress 同口径）；落盘容量/预留/写入失败按存储哨兵返回（入口 507），不退回内存。留在内存的输出因此不超过 1 倍入口限额，峰值不超过 2 倍 | `TestSanitizeJSONRequestBodySpoolsOversizedSanitizedBodyWithoutDiskCache`（1 MiB 限额、整份 raw NUL 输入：断言结果为落盘、长度 `原长 + 2*rawNULs`、`TotalAlloc` 增量 0.659 倍输入、上游字节无 raw NUL、解码后全为 U+FFFD；去掉新分支即红——实测输出 3,145,740 字节留在内存、`IsDisk()` 为假）、`TestSanitizeJSONRequestBodyOversizedSpoolFailureDoesNotFallBackToMemory`（缓存目录父路径是普通文件时按存储哨兵失败、不置扫描完成标记、原 storage 不变；去掉该分支时 `SanitizeJSONRequestBody` 返回 nil）、`TestSanitizeJSONRequestBodyKeepsSanitizedBodyWithinCeilingInMemory`（未超上限的小 body 仍留内存，防止改成一律落盘） |
| 第 15 轮把 `bytes.IndexAny` 换成两次 `bytes.IndexByte` 时，第二次扫完整个剩余块：`feed` 每命中一个转义只前进 1 字节再重扫，稠密转义 body 变成每个 32 KiB 块内二次方（lane C 第 16 轮 P1） | NUL 只在「第一个反斜杠之前」的前缀里找（`jsonNULTriggerIndex`），恢复线性。本机 CPU 时间对比（1 MiB、按生产 32 KiB 分块、min-of-3）：纯文本 0.1ms（`IndexAny` 0.5ms）、转义每 200B 0.2ms（0.8ms）、每 50B 0.5ms（1.3ms）、每 6B 5.8ms（8.7ms）、交替反斜杠 8.6ms（12.9ms）——各密度都优于 `IndexAny`；整块扫的写法对应 2.9 / 10.5 / 187.7 / 279.6 ms | `TestScanJSONBodyForNULIsLinearForDenseEscapes`（8 MiB 交替反斜杠，用 `getrusage` 的进程 CPU 时间而不是墙钟，免被并发负载带偏；实测 119ms、lane A 独立复测 117.4/117.5/119.5/139.7ms，上限 0.5s；把第二次 `IndexByte` 改回整块扫描后实测 2313ms（lane A 独立复测 2261ms）即红；第 18 轮起该文件按 `unix && !race` 排除，`-race` 构建下不编入（同一份正确实现 `-race` 实测 987ms，lane A 970.6ms）——注释原先「约 1.1 秒 / 慢近 90 倍」与本行数字自相矛盾，已改为只报同一口径实测值）。`TestJSONNULScannerFastPathMatchesPushReference` 继续钉语义 |
| 已带存储哨兵的错误被 `nulBodyStorageFailure` 再套一层 `required disk body storage write failed`，日志把缓存 Seek 故障归因成磁盘写（lane C 第 16 轮 P3-1） | 透传条件改用 `IsRequestBodyStorageError(err)`（含新哨兵与 required-disk 三哨兵），已带哨兵的错误原样返回；注释同步 | `TestNulBodyStorageFailureKeepsExistingSentinel`（透传条件退回三项 `errors.Is` 列表即红） |
| 注释写 opaque 守卫「实际走不到」（lane A 第 16 轮 P3-1，也是对第 15 轮那条 lane C 结论的更正） | 改为：ingress 首次清洗时 metadata 未写入不走这里；ingress 写入 metadata 之后，同一请求的后续入口（`Distribute`、`GetAndValidateRequest`）会先命中该守卫短路，位置排在扫描完成标记之前 | `TestSanitizeJSONRequestBodySkipsOpaqueReplayBodyWhenMarked`（metadata 标记 opaque + 含 raw NUL 的 body：断言不改写、不置已清洗与扫描完成标记；删掉守卫即红） |
| 触发扫描注释把 `bytes.IndexAny` 说成「逐 rune 扫描」（lane A 第 16 轮 P3-2） | 按 Go 1.27.5 实现改写：`len(s) > 8` 且 cutset 为纯 ASCII 时 `IndexAny` 走 256 字节位图表、每次调用重建该表，只有 ≤8 字节缓冲才逐 rune 解码；新注释给出实测对比与「必须按前缀界定」的理由 | 文档核对 |
| 测试注释仍写「快速跳段（IndexAny）」（lane A 第 16 轮 P3-3） | 改成 `jsonNULTriggerIndex` | 文档核对 |
| `TestRelayMapsChannelLoopBodyStorageFailureTo507` 的 `failAfter: 5` 没有固定失败位置，前置阶段增减一次 Seek 就会静默退回只覆盖 site1（lane A 第 16 轮 P3-4 / lane C 第 16 轮 P3-3） | 用例补两条断言：路由轨迹 `AttemptedChannels` 恰有一条且是被选中的渠道（只有进入通道循环才会记录），以及 `seekCount == 6`；注释列出前 5 次 Seek 的归属（#1-#3 清洗、#4-#5 `UnmarshalBodyReusable`） | 把 `failAfter` 改成 4 时通道轨迹断言红（失败落在 `UnmarshalBodyReusable`，`AttemptedChannels` 为空） |
| `UnmarshalBodyReusable` 的 4 处哨兵包装没有任何用例固定住，且注释/CR 把 `GetRequestBody` 说成「新哨兵唯一的真实路径」（lane A 第 16 轮 P3-5） | 补 `TestUnmarshalBodyReusableStorageFailuresKeepSentinel` 四个子用例（磁盘解码前 Seek、磁盘解码后 Seek、内存 `Bytes()` 读回失败、内存复位 Seek 失败），并把「唯一的真实路径」改为按用例点名 | 4 处 `%w` 改回 `%v` 后四个子用例全红 |
| §3 台账有两行编号 15、`a465f668e` 未登记为被评稿、`14c` 行排在 `16` 之后（lane A 第 16 轮 P3-6 / lane C 第 16 轮 P3-2） | 台账按轮次重排为 13 / 14 / 14c / 15 / 16 / 17，第 16 行填冻结提交号 `a465f668e988d123a536c6d4ac46b8f96556e901` 并写入两路 delta 复评结论 | 文档核对 |

第 18 轮（lane C 第 17 轮 1 P2 + 4 P3 的处理，以及对第 17 轮 race 证据的自查）：

| 发现 | 处理 | 钉住它的测试 / 实测 |
| --- | --- | --- |
| 第 17 轮记的 `go test -race ./common` 退出码 0 里**没有**这条复杂度钉：用例名误写成 `TestScanJSONBodyForNLUIs...`（`NUL` 的 U/L 换位），过滤串里的 `TestScanJSONBodyForNUL` 选不中它（lane C P3-1 要求过滤串「可证明选中」，一查就露） | 改名 `TestScanJSONBodyForNULIsLinearForDenseEscapes`；并把 `-race` 的口径写进文件头与 §5：同一份正确实现 plain 构建实测 119ms、`-race` 实测 987ms（instrumentation 把每次内存访问的 CPU 放大约 8 倍），0.5s 上限只在非 race 构建成立 | `go list -f '{{.TestGoFiles}}' ./common` 含 `json_body_text_cpu_unix_test.go`、`go list -race -f ...` 不含；`go test ./common -list '<第 17 轮过滤串>'` 现在能列出该用例（旧名下同一命令无命中） |
| 该用例在 `-race` 下必红（lane C P2），而 CI 的 `race-tests` 作业范围是 `./service ./model ./relay ./relay/common ./relay/helper`，不含 `./common` | 构建标签改为 `//go:build unix && !race`，注释给出两个实测数字与理由。不把 race 阈值放宽到 1s 以上——那等于让「块内二次方」和「被 instrumentation 拖慢的线性」无法区分，门禁就挡不住它本该挡的回归 | 上面两条 `go list` 对照；`-race ./common` 全量复跑退出码 0（见 §5） |
| `spoolSanitizedNULReader` 的 `MaxDiskBytes` 取 `GetDiskCacheMaxSizeBytes()`，磁盘缓存关着也照用这个配额，文档没写（lane C P3-2） | 保留该取值（与 `middleware/codex_local_compaction_ingress.go:131` 同口径，不因清洗抬高配额），在函数注释与 §6 写明运维约束：`disk_cache_max_size_mb` 必须容得下最坏清洗输出 `3*MAX_REQUEST_BODY_MB`（默认 1024MB 对 384MB），调小后含大量 raw NUL 的大 body 会拿 507 | 文档 + `TestSanitizeJSONRequestBodySpoolsOversizedSanitizedBodyWithoutDiskCache` 继续钉「不看开关也落盘」 |
| §6 把「单请求内存峰值不超过约 2 倍限额」写成全局上界，实际是**清洗这一步**的上界：`diskStorage.Bytes()` 会 `make([]byte, d.size)` 整份物化，后续阶段照样把落盘 body 拉回内存（lane C P3-3） | §6 改成步骤级口径，并点名 `Bytes()` 的调用点（`middleware/distributor.go:73`、`service/channel_affinity.go:316`/`:463`、`relay/helper/billing_expr_request.go:99`、`common/gin.go:191`/`:363`） | 文档核对（`common/body_storage.go:512-544` 的 `Bytes()` 实现即为证据） |
| 两条配额用例隐含要求缓存目录可写且留白 128 MiB，文档只在落盘重写处提过（lane C P3-4，与第 7 轮那条 P3 同源） | §6 单列一条，写明这是有意的环境耦合：缓存卷放不下时测试红，等价于该部署在生产会对同尺寸 body 返回 507；不加 `t.Skip` 把它变成静默通过 | 文档 |
| CPU 线性用例的注释数字与 CR §5 的实测自相矛盾：注释写「约 1.1 秒、比 `IndexAny` 慢近 90 倍」，同一文件第 42 行与注入 43 写 2313ms（lane A P3-2） | 注释改成只报同一口径的两个实测值（8 MiB 交替反斜杠：前缀界定 119ms、整块扫 2313ms，约 19 倍），不再引用跨口径的 `IndexAny` 倍数；lane A 独立复测 117.4/117.5/119.5/139.7ms 与 2261ms 一并记进 §4 |
| 两条「介质变了」的用例不关闭清洗后的 required-disk storage，每次跑在默认缓存目录留下 2 个约 1 MiB 文件，且新依赖缓存卷可写 + 128 MiB 留白（lane A P3-3） | 两条用例各加 `t.Cleanup(func() { CleanupBodyStorage(context) })`，收尾口径与 `middleware/body_cleanup.go` 一致；§6 写明环境依赖，不加 `t.Skip` | 本机 A/B（`$TMPDIR/new-api-body-cache` 文件数）：改前两用例单独跑 `delta=2`、`du` 增 2,056KB；改后同一命令 `delta=0`，两条仍 PASS |
| 强制落盘的运行前置还差两项、内存峰值倍数缺限定语（lane A P3-4） | §6 补：`disk_cache_max_size_mb=0` 时 `validateRequiredDiskBodyStorageOptions` 判容量不足 → 507（第 16 轮之前这类 body 在内存里成功）；磁盘缓存关闭的部署从此也会把请求体原文写进缓存目录（`0600`、请求结束删除、残留靠启动清扫或人工触发），属数据驻留口径变更，同步进 CHANGELOG；「不超过 2 倍」加「默认部署」限定，`ResponsesOpaqueReplayIngressMaxMB=768` 这类更宽入口的原 body 本身可在堆上 | 文档 + lane A 的 `MaxSizeMB=0` 探针实测 |

第 19 轮（lane A 对 `0d7fb3957` 的 delta 复评，基线 `dc9194c2c`）：

| 发现 | 处理 | 钉住它的测试 / 实测 |
| --- | --- | --- |
| 上一轮的泄漏修复只靠注释与一次人工 A/B，没有任何用例挡着：删掉两处 `t.Cleanup(CleanupBodyStorage)` 后两条用例仍全绿（lane A P3-1） | 新增 `bodyCacheLeakCheck(t)`（快照 `GetDiskCacheDir()` 目录名集合，收尾后断言**没有新增**条目），在两条用例里先注册断言、再注册收尾，靠 `t.Cleanup` 后进先出保证顺序。用快照差集而不是 `require.Empty` 整个目录，是因为同包其他用例也会留下缓存文件 | 注入：删掉两处 `t.Cleanup(func() { CleanupBodyStorage(context) })` → 两条用例同时红，失败信息就是「请求结束后不得残留 body 缓存文件」；装回来两条恢复 PASS（本机 `go test ./common -count=1 -run '…AllowsGrowthAtExactBodyLimit|…AllowsActiveEscapeAboveDefaultMax'`，输出 `ok 0.095s`） |
| §6 的测试环境依赖只点名三条用例里的一条，也没写清这条依赖压不下去（lane A P3-2） | §6 补名三条用例，并写明留白是常量 `jsonNULRewriteMinFreeBytes=128MiB`（与 body 大小无关）、`defaultRequestBodyMaxBytes` 最小可配 1 MiB，所以 1 MiB 落盘已是下限；真要脱离该依赖应给 `MinFreeBytes` 加包级 seam，而不是 `t.Skip` 或缩 body | lane A 的 `info.Free=64MiB` 注入实测（三条红、一条绿），已记进 §6 |
| §4 写「`-race ./common` 全量复跑退出码 0（见 §5）」，而 §5 只记了过滤串那条，指针不精确（lane A 非定级备注） | §5 第 18 轮表补一行全量 `-race ./common`，并把 §4 的指针落到该行 | 见 §5 |

跟进项（不进本分支，按任务另开）：

- 复杂度钉改成**同一构建模式内的相对基线**（同一次用例里既跑前缀界定版也跑整块扫/`IndexAny` 参考版，断言前缀界定 ≤ 2 倍参考），这样 instrumentation 对两侧同向放大、race 构建也能编入，不再需要 `unix && !race` 排除。lane A 的数支持该分界：前缀界定 8.6ms/MiB、`IndexAny` 12.9ms/MiB、整块扫 279.6ms/MiB。注意「按 body 尺寸归一化/比斜率」测不出这一类回归——块内二次方对总长仍是线性的（1 MiB 279.6ms → 8 MiB 2271.5ms，约 8.1 倍）。
- 在性能设置保存时校验 `disk_cache_max_size_mb ≥ 3×MAX_REQUEST_BODY_MB + 128MiB 留白`，把意外 507 挡在运维改值那一刻，而不是在清洗路径上破例越预算。
- `TestVideoProxyRequestToLoopbackIsBlockedBySSRFGuard` 的顺序敏感（累计 13 次采样 1 次红，冻结树与基线各 3 次全绿）单独开 issue 追，与本补丁无关。


## 5. 验证记录

### 第 18 轮门禁（被评稿 `0d7fb3957`，收尾树，2026-12-28 19:4x–19:5x，本机 `/private/tmp/nul-e2e`）

退出码一律取被测命令本身：脚本先把输出写进文件、再单独读 `$?`（第 17 轮的脚本用
`... | tail -N; echo rc=$?`，那个 0 是 `tail` 的退出码，归因方式不对，本轮起改掉）。

| 命令 | 退出码 | 结果 |
| --- | --- | --- |
| `gofmt -l common middleware relay controller constant` | 0 | 无输出 |
| `go vet ./common ./middleware ./controller ./relay ./relay/helper ./constant` | 0 | 无输出 |
| `go test ./common ./middleware ./relay ./relay/helper ./controller ./router -count=1` | 0 | 六包全部 ok |
| `go test ./common ./middleware ./relay/helper ./controller -count=1 -shuffle=on` | 0 | 乱序通过 |
| `go test -race ./common -run 'TestJSONNUL\|TestSanitizeJSONRequestBody\|TestRewriteDiskBody\|TestBodyStorageLooksLikeJSON\|TestScanJSONBodyForNUL\|TestUnmarshalBodyReusable\|TestNulBodyStorageFailure' -count=1` | 0 | ok 29.6s；复杂度钉按 `unix && !race` 不编入，因此这条 ok 不再依赖「选不中」 |
| `go test -race ./controller -run 'TestRelayBodyPreparationFailureDoesNotRecordUsedChannel\|TestRelayMaps\|TestCountClaudeTokensMapsBodyStorageFailureTo507' -count=1` | 0 | ok 2.1s |
| `go test -race ./common -count=1`（**全量**，不带 `-run`） | 0 | ok 47.6s；§4 第 19 轮提到的「race 全量」指针落在这一行 |
| `make verify-versioning` | 0 | 版本清单一致、CHANGELOG 结构有效、Unreleased 有条目 |
| `go test ./common -list '<同上一条过滤串>' \| grep -c '^TestScanJSONBodyForNULIsLinearForDenseEscapes$'` | 0 | 命中 1（第 17 轮同名过滤对旧名命中 0，即那条 race 记录没跑过它） |
| `go list -f '{{.TestGoFiles}}' ./common \| grep -c json_body_text_cpu_unix_test.go` | 0 | 1（非 race 构建编入） |
| `go list -race -f '{{.TestGoFiles}}' ./common \| grep -c json_body_text_cpu_unix_test.go` | 1 | 0（race 构建不编入，grep 无命中即预期） |
| `go test ./common -run TestScanJSONBodyForNULIsLinearForDenseEscapes -count=1 -v` | 0 | PASS，实测 118.8ms |

### 第 19–20 轮门禁（被评稿 `c45f3bc62`，采样 2026-12-28 20:2x–20:4x，本机 `/private/tmp/nul-e2e`）

| 命令 | 退出码 | 结果 |
| --- | --- | --- |
| `go test ./common -count=1` | 0 | ok 17.1s |
| `go test ./common -count=1 -shuffle=on` | 0 | ok 32.8s |
| `go vet ./common`、`gofmt -l common` | 0 | 无输出 |
| 泄漏断言注入（删掉两处 `t.Cleanup(CleanupBodyStorage)`，保留断言注册） | 1 | 两条用例 FAIL，红因即残留文件（`Should be empty, but was [body-….tmp]`）；装回后 PASS、目录 0 残留 |
| 两处 `t.Cleanup` 注册顺序对调（lane A 复核） | 1 | 两条同样红——顺序写错是响亮误红而非静默失效，钉有效 |
| 补 `os.IsNotExist` 分支**前**的探针：Path 指向不存在的父目录（lane A，`c45f3bc62`） | 1 | 以 `no such file or directory` 失败，红因不是泄漏 → 该分支不可由现有两条用例触达，属防御性代码 |
| 补分支**后**的两个探针（lane A，`0ad0d8059`，一次性验证、未留常驻用例） | 0 / 1 | Path 指向不存在目录 → PASS（不再假红）；Path 指向普通文件（`not a directory`，`IsNotExist=false`）→ 仍按 `require.NoError` FAIL，真 I/O 问题照样响。回归确认泄漏钉未被削弱：删两处收尾仍两条红、红因是残留文件 |
| lane A 独立复跑（`/tmp/nul-d20-a` @ `c45f3bc62`） | 0 | 六包 `-count=1`、`./common -shuffle=on` 与固定种子 1/7/13/29、全量 `-race ./common`（50.0s）、`go vet`、`gofmt`、`make verify-versioning` 逐项 0 |

另：第 17 轮记的 `-race ./common` 那条 ok 已按事实更正——当时用例名拼成 `...ForNLU...`，
过滤串选不中它，所以那条记录不代表该用例在 race 下通过；改名后同一条在 `-race` 下实测
987ms（lane A 独立复测 970.6ms）超过 0.5s 上限，正是本轮把它按 `unix && !race` 排除的原因。
lane A 另在 `./controller` 的 `-shuffle=13` 复现一次
`TestVideoProxyRequestToLoopbackIsBlockedBySSRFGuard` 红（9 次采样 1 次，冻结树与基线
`a465f668e` 各 3 次全绿），与本补丁无因果关系，按项目规则登记为独立问题、不在本分支顺手改。

采样时间 2026-12-28 03:1x（第 7 轮）/ 03:3x（第 8 轮）/ 03:5x（第 9 轮）（本机独立工作树；第 7 轮在 `/private/tmp/new-api-nul-final.KKpo9H`，第 8、9 轮在 `/private/tmp/new-api-nul-r8.66967`）。

| 命令 | 退出码 | 结果 |
| --- | --- | --- |
| `go test ./common ./middleware ./relay ./relay/helper ./controller -count=1` | 0 | 全部 ok |
| `go vet ./common ./constant ./relay/helper ./middleware ./controller ./relay` | 0 | 无输出 |
| `gofmt -l common constant relay middleware controller` | 0 | 无输出 |
| `go test ./relay -run TestClaudeRelayNULRequestBodyReachesUpstreamSanitized -v` | 0 | converted / passthrough 两子测试 PASS |
| `make verify-versioning` | 0 | 版本清单一致、CHANGELOG 结构有效、Unreleased 有条目 |
| `go test ./router -count=1` | 0 | ok |
| `go test ./common ./middleware ./relay ./relay/helper ./controller ./router -count=1` | 0 | 六包全部 ok |
| `go test ./common ./middleware ./relay/helper ./controller -count=1 -shuffle=on` | 0 | 乱序通过，无跨用例泄漏 |
| `go test -race ./common -run 'TestJSONNUL\|TestSanitizeJSONRequestBody\|TestRewriteDiskBody\|TestBodyStorageLooksLikeJSON' -count=1` | 0 | 无 race（第 12 轮收尾树复跑） |
| `coderabbit review --agent --base-commit 510ec4ba878f01dfea9e931f93c2d8b547774c9c --fresh --committed`（第 11 轮，被评稿 `afb96f59d`） | 0 | `outcome: completed`、findings 2、reviewedFiles 15/15；两条见 §4 第 12 轮表 |
| `coderabbit review --agent --base-commit 510ec4ba878f01dfea9e931f93c2d8b547774c9c --fresh --committed` | 0 | `outcome: completed`、findings 5、reviewedFiles 15/15（全部改动文件） |
| `git rev-parse HEAD:.coderabbit.yaml` | 0 | blob `48a106b0b0833ac0a7cd3d04c2c69d70d1e42669`（740 字节，无凭据字段），随冻结提交读入 |

故障注入（每次都还原，收尾 `git status --porcelain` 为空）：

1. 还原 `emit` 的 `sink == nil` 短路 -> `TestJSONNULDetectModeKeepsNoOutput` 红（`out=131088`）。
2. 还原 `rawNULs <= 0` 早退 -> `TestSanitizeJSONRequestBodyAllowsActiveEscapeAboveDefaultMax` 红。
3. `feed` 快速路径去掉 `emit(data[:index])` -> 差分测试红（`aaa` + 反斜杠输入）。
4. 删 `Distribute` 的清洗调用 -> `TestDistributeSanitizesNULRequestBodyBeforeChannelSelection` 全红。
5. 中性化 ingress 清洗调用（保序不改位置）-> `TestCodexResponsesOpaqueReplayIngressSanitizesRawNULBeforeMetadataScan` 两子测试红在 `invalid Responses opaque replay request body`。
6. 去掉 `GetAndValidateClaudeRequest` 的清洗下沉 -> `TestCountClaudeTokensSanitizesNULText` 红（400）。
7. 去掉 warn 去重判断 -> `TestSanitizeAndLogJSONBodyWarnsOncePerRequest` 红（3 条 warn）。
8. 恢复「非超限错误不包哨兵」-> `TestSanitizeJSONRequestBodyWrapsStorageFailureWithSentinel` 红。
9. `jsonNULSniffByteLimit` 改回 64 -> `TestSanitizeJSONRequestBodySniffWindowCoversLeadingWhitespace` 红（300 字节前导空白用例）。
10. 恢复 `MaxDiskBytes` 抬升并把留白改回 0 -> `TestSanitizeJSONRequestBodyDiskRewriteRespectsDiskCacheQuota` 红。
11. 去掉落盘重写失败时的扫描完成标记 -> `TestSanitizeJSONRequestBodyKeepsContextCancellationOutOfStorageSentinel` 红。
12. 去掉 `nulBodyStorageFailure` 的 context 短路 -> 同一测试红（取消被标成存储故障）。
13. 落盘分支退回普通重建 -> `TestSanitizeJSONRequestBodyRewritesRealDiskBody` 红（清洗后不再是落盘介质）。
14. 删 `finish` 的 `emitBackslashes` -> `TestJSONNULScannerFinishKeepsUnclosedEscapePrefix` 红。
15. `nulBodyStorageFailure` 整体返回原错误 -> `TestSanitizeJSONRequestBodyWrapsStorageFailureWithSentinel` 红。
16. 放宽断言后恢复 `MaxDiskBytes` 抬升 + 留白 0 -> `TestSanitizeJSONRequestBodyDiskRewriteRespectsDiskCacheQuota` 仍红。
17. 判定吞掉读错（非 EOF 也返回 false, nil）-> `TestSanitizeJSONRequestBodySniffStorageFailureIsNotSilent` 红。
18. 判定把首字节一律当 JSON -> `TestSanitizeJSONRequestBodySkipsBinaryBodyWithoutContentType` 红。
19. 去掉 reader 关闭后的补删调用 -> `TestRewriteDiskBodyRemovesOriginalCachePath` 红。
20. 停用落盘重写（退回内存重建）-> `TestSanitizeJSONRequestBodyRewritesRealDiskBody` 红。
21. 交换补删与 reader 关闭的顺序 -> `TestRewriteDiskBodyRemovesOriginalCachePath` 红（事件序不符）。
22. 去掉缺省 CT 判定的 defer 游标复位 -> `TestBodyStorageLooksLikeJSONRestoresCursor` 红（下游只读到半截 body）。
23. 从 ingress 成功用例里去掉 `BodyStorageCleanup` -> 该用例红（缓存目录残留文件）。
24. 去掉缩减层的流式清洗包装 -> `TestCodexLocalCompactionReductionSanitizesOversizedRawNULBody` 红（33 MiB body 停在缩减层 400）。
25. 去掉预扫描后的 Seek 复位 -> `TestSanitizeJSONRequestBodyLeavesSharedCursorStorageReadable` 红（下游只读到空 body）。
26. 去掉无 NUL 分支的扫描完成标记 -> `TestSanitizeJSONRequestBodyMarksScanCompleteWithoutNUL` 红。
27. `%w: %w` 改回 `%w: %v` -> `TestSanitizeJSONRequestBodyWrapsStorageFailureKeepsInnerIdentity` 红。
28. 删掉 `GetAndValidateRequest` 顶层清洗 -> `TestGetAndValidateRequestSanitizesRawNULForOpenAIFormat` 红。
29. 删掉 `CountClaudeTokens` 的存储故障映射 -> `TestCountClaudeTokensMapsBodyStorageFailureTo507` 红（400）。
30. 删掉「上下文已有 storage 时按存储故障归类」分支 -> `TestDistributeMapsBodyStorageFailureWithoutLeakingPaths/cached_storage_seek_failure` 红。
31. 恢复 `rawNULs == 0 && storage.IsDisk()` 早退 -> `TestSanitizeJSONRequestBodyRewritesDiskBodyWithLegalEscape`、`TestCodexResponsesOpaqueReplayIngressRewritesDiskBodyWithLegalEscape`、`TestClaudeRelayNULRequestBodyReachesUpstreamSanitizedFromDisk` 三条全红（实测：common 0.09s / middleware 0.12s / relay 0.26s 内失败），还原后转绿。
32. 短路内存分支的流式写盘条件 -> `TestSanitizeJSONRequestBodyStreamsToDiskWhenOutputCrossesThreshold` 红（总分配 16,196,440 = 3.09 倍输入，超过 2 倍上限），还原后 0.11 倍。
33. 删掉 compaction 的 `Changed()` 分支 -> `TestCodexLocalCompactionReductionSanitizesOversizedRawNULBody` 红（无已清洗标记与 warn）。
34. 给嗅探循环注回 4096 字节上限 -> `TestSanitizeJSONRequestBodySniffWindowCoversLeadingWhitespace` 红（5000 / 200000 空白两子用例）。
35. `sizeHint` 条件改回 `sizeHint > 0 && ...` -> `TestScanJSONBodyForNULZeroSizeHintUsesMinimumChunk` 红（4096 期望得到 32768）。
36. 去掉 `controller.Relay` 的两处 `IsRequestBodyStorageError` 分类分支 -> `TestRelayBodyPreparationFailureDoesNotRecordUsedChannel` 与 `TestRelayMapsBodyStorageFailureTo507WithoutLeakingPath` 红（507 变 400）。
37. 去掉 `GetRequestBody` 的哨兵包装 -> 第 14 轮那两条用例仍绿（它们的失败走 `nulBodyStorageFailure` 包出的 required-disk 哨兵）；第 16 轮补的三条用例（非 JSON Content-Type / 通道循环 / RelayTask）在去掉哨兵包装或谓词里的 `ErrRequestBodyStorageUnavailable` 项后全红（400）。
38. `jsonNULTriggerIndex` 的 `backslash < nul` 判断改错 -> `TestJSONNULScannerFastPathMatchesPushReference` 红。
39. 去掉 `GetRequestBody` 的哨兵包装 -> `TestRelayMapsNonJSONCachedStorageFailureTo507`、`TestRelayMapsChannelLoopBodyStorageFailureTo507`、`TestRelayTaskMapsBodyStorageFailureTo507` 全红。
40. 谓词去掉 `ErrRequestBodyStorageUnavailable` 项 -> 同上三条全红。
41. 关掉 site2 分类分支 -> `TestRelayMapsChannelLoopBodyStorageFailureTo507` 红；关掉 site3 分类分支 -> `TestRelayTaskMapsBodyStorageFailureTo507` 红。
42. 内存分支去掉「清洗输出超过入口限额即 required-disk 落盘」 -> `TestSanitizeJSONRequestBodySpoolsOversizedSanitizedBodyWithoutDiskCache` 红（3,145,740 字节留在内存、`IsDisk()` 为假），`TestSanitizeJSONRequestBodyOversizedSpoolFailureDoesNotFallBackToMemory` 红（缓存目录不可写时返回 nil 而不是存储哨兵）。
43. 第二次 `IndexByte` 改回扫完整个剩余块 -> `TestScanJSONBodyForNULIsLinearForDenseEscapes` 红（8 MiB 交替反斜杠进程 CPU 2313ms，修复后 119ms）。
44. 删掉 opaque 守卫 -> `TestSanitizeJSONRequestBodySkipsOpaqueReplayBodyWhenMarked` 红（回放 body 被改写）。
45. `UnmarshalBodyReusable` 四处 `%w: ... : %w` 改回 `%v` -> `TestUnmarshalBodyReusableStorageFailuresKeepSentinel` 四个子用例全红。
46. `nulBodyStorageFailure` 的透传条件退回三项 `errors.Is` 列表 -> `TestNulBodyStorageFailureKeepsExistingSentinel` 红（已带 `ErrRequestBodyStorageUnavailable` 的错误被再包一层 required-disk 写失败）。
47. site2 用例的 `failAfter: 5` 改成 4 -> 通道轨迹断言红（`AttemptedChannels` 为空，失败落在 `UnmarshalBodyReusable` 而非通道循环）。

第 12、13、14、15、16、17 轮改动后的门禁复跑（均在 `/private/tmp/nul-e2e` 收尾树上；第 16、17 轮因评审并发负载耗时偏高；第 17 轮收尾树重跑：common 24.4s / middleware 9.1s / relay 11.2s / relay/helper 24.1s / controller 29.2s / router 0.5s）：六包 `go test -count=1` 全 ok；六包 `-shuffle=on` 退出码 0；`go test -race ./common -run 'TestJSONNUL|TestSanitizeJSONRequestBody|TestRewriteDiskBody|TestBodyStorageLooksLikeJSON|TestScanJSONBodyForNUL'` 退出码 0；`go test -race ./controller -run 'TestRelayBodyPreparationFailureDoesNotRecordUsedChannel|TestRelayMapsBodyStorageFailureTo507WithoutLeakingPath|TestCountClaudeTokensMapsBodyStorageFailureTo507'` 退出码 0；`go vet` 与 `gofmt -l` 无输出；`make verify-versioning` 退出码 0。

### 端到端验收（真实上游，2026-12-28 08:47，本机）

用被评稿 `afb96f59d` 编出的二进制（`go build`，前端 dist 只改 `new-api-release.json` 的版本标记以便本地启动，不影响中继路径）连隔离开发环境的 PostgreSQL 与 Redis，端口 3011；渠道 253（type 1，straitapi）的 `deepseek-v4.1-flash` 为真实上游。

| 请求 | 新（3011，本补丁） | 旧（3001，未含本补丁） |
| --- | --- | --- |
| `/v1/chat/completions`，content 含 raw NUL | 200，`prompt_tokens=3` | 400 `Invalid request: skip JSON field value: JSON string contains control character` |
| `/v1/chat/completions`，content 含 `\u0000` 转义 | 200，`prompt_tokens=3` | 200（转义本就是合法 JSON） |
| `/v1/chat/completions`，无 NUL 对照 | 200，`prompt_tokens=2` | 200 |
| `/v1/messages/count_tokens`，content 含 raw NUL | 200，`{"input_tokens":4}` | 400 `jsontext: invalid character '\x00' in string ... within "/messages/0/content"` |

真实上游接受了替换后的内容并返回正常补全，模型自述「hello 与 world 之间有编码问题」，说明送上去的是 U+FFFD 而不是被丢弃；网关日志出现 3 条 warn（`request JSON contained NUL text (raw NUL byte or legal \u0000 escape); replaced with U+FFFD`），计费日志为 type 2 正常消费行。

同一实例再打 Claude 协议（`/v1/messages`，Anthropic 型渠道 `DeepSeek-V4.1-Flash`，08:57）：

| 请求 | 新（3011） | 旧（3001） |
| --- | --- | --- |
| `/v1/messages`，content 含 raw NUL | 200，thinking 里出现 `hi�there` | 400 `Invalid request: skip JSON field value: JSON string contains control character` |
| `/v1/messages`，content 含 `\u0000` 转义 | 200，同样出现 U+FFFD | 200 |
| `/v1/messages`，无 NUL 对照 | 200 | 200 |

网关日志该轮新增 2 条 warn（raw 与 escape 各一，plain 不记）。

## 6. 保留项与未覆盖

- 真实上游已覆盖 OpenAI 兼容的 chat 路径（渠道 253 的 `deepseek-v4.1-flash`）与 Claude 协议的
  `/v1/messages`（Anthropic 型渠道，`DeepSeek-V4.1-Flash`），见 §5 端到端。Gemini 协议、以及
  Codex opaque 回放入口在真实 Codex 客户端下的行为仍未线上验证，只有 httptest 上游与网关内
  测试的证据。
- 落盘 body 的改写保持落盘介质，不再进内存（`rewriteDiskBackedNULBody`）。清洗后的
  **输出长度**恒为 `size + 2*rawNULs`（整份 raw NUL 时 1 字节换 3 字节，最坏为原长 3 倍），
  storage 上界取 `max(配置限额, size + 2*rawNULs)`——`max(...)` 是上界而不是输出长度，作用
  是让恰好等于限额的 body 含 NUL 后不因清洗变 413（`MAX_REQUEST_BODY_MB=1` 时 1,048,570
  字节输入实测输出 3,145,658 字节并通过）。**留在内存的输出不超过入口限额**（「不超过 2 倍」只在入口限额等于内存上限的默认部署成立；走更宽入口的 body，如 `ResponsesOpaqueReplayIngressMaxMB=768`，其原 body 本身即可驻留堆上）：超过就走
  required-disk 流式落盘（第 17 轮补，见下条）。入口限额有两道：`initConstantEnv`
  在 `MAX_REQUEST_BODY_MB` 未设时把 `constant.MaxRequestBodyMB` 设为 128，默认部署下
  `defaultRequestBodyIngressMaxBytes`（`DecompressRequestMiddleware` 用）与
  `defaultRequestBodyMaxBytes`（取 body 缓存时用）都是 128 MiB；只有把 `MAX_REQUEST_BODY_MB`
  显式设为 0 或负数时，前者回退 32 MiB、后者回退 128 MiB。默认部署（磁盘缓存关闭）下单个
  请求的内存峰值不超过约 128 MiB 原 body + 128 MiB 清洗输出；清洗输出超过入口限额时按
  required-disk 流式落盘，落盘不可用按 507 失败，不再退回内存物化。这是**步骤级**上界，不是整请求的内存上界：
  `diskStorage.Bytes()` 会 `make([]byte, d.size)` 整份物化（`common/body_storage.go:512-544`），后续阶段照样把落盘 body
  拉回内存（`middleware/distributor.go:73`、`service/channel_affinity.go:316`/`:463`、
  `relay/helper/billing_expr_request.go:99`、`common/gin.go:191`/`:363`）——本改动消除的是「清洗步骤再复制一份最坏 3 倍
  输出」这一项，不声称全链路不超过 2 倍限额。实测 32 MiB 全 raw NUL：清洗输出 100,663,310 字节
  （3.0 倍输入），`SanitizeJSONRequestBody` 单次调用总分配 235,352,392 字节（7.0 倍输入，
  含首次把请求体落成 storage 的那份拷贝），常驻堆增量约 1 倍输出；8 MiB 全 raw NUL 在 lane C
  独立复测 `TotalAlloc` 7.06 倍输入、调用后堆增量 42,370,320 字节。落盘重写按
  `GetDiskCacheMaxSizeBytes()` 判定容量、留白 128 MiB，清洗后超出配额时按 507 失败：即接近
  配额上限的大 body 一旦含大量 raw NUL 会被拒，这是「不绕过限额」的代价，已用测试钉住。
  该配额取自 `disk_cache_max_size_mb`（默认 1024MB），**与磁盘缓存开关无关**——第 17 轮新增的「内存超限强制落盘」
  用的也是它，与 `middleware/codex_local_compaction_ingress.go:131` 同一口径。运维含义：把该值调到低于最坏清洗输出
  `3*MAX_REQUEST_BODY_MB`（默认 3×128=384MB）时，含大量 raw NUL 的大 body 会拿 507；默认部署不会。
- 强制落盘依赖缓存目录可写且留白 128 MiB：磁盘缓存被关掉的部署若缓存卷写满或只读，
  含大量 raw NUL 的大 body 会拿到 507，而不是像第 16 轮之前那样在内存里扛住。这是
  「不静默放大内存」的代价，已用 `TestSanitizeJSONRequestBodyOversizedSpoolFailureDoesNotFallBackToMemory`
  钉住行为。留白取值与 required-disk 重写共用 `jsonNULRewriteMinFreeBytes`，未按 body 大小
  或磁盘容量另算。同一条依赖落在**三条**测试上：
  `TestSanitizeJSONRequestBodySpoolsOversizedSanitizedBodyWithoutDiskCache`、
  `TestSanitizeJSONRequestBodyAllowsGrowthAtExactBodyLimit`、
  `TestSanitizeJSONRequestBodyAllowsActiveEscapeAboveDefaultMax`——它们都要在缓存目录真的写出文件，
  因此需要缓存卷可写且留白 ≥128 MiB；不给它们加 `t.Skip`，该卷放不下等价于这种部署对同尺寸真实 body
  返回 507（第 7 轮同源 P3 的延续）。这条依赖**压不下去**，别指望把 body 改小绕过：留白是固定常量
  `jsonNULRewriteMinFreeBytes = 128 MiB`（`common/json_body_text.go:342` 定义，`:456` 传给 `MinFreeBytes`，与 body 大小无关），
  而 `defaultRequestBodyMaxBytes()` 在 `MaxRequestBodyMB ≤ 0` 时回退 128（`common/gin.go:60-66`），
  配置能设的最小限额就是 1 MiB，所以这两条用例落的 1 MiB 盘已经是下限。lane A 的复核佐证：把
  `common/system_monitor_unix.go:29` 的 `info.Free` 注入成 64 MiB 后，上述三条全红
  （`required disk body storage reserve unavailable: free space is unavailable`），只有
  `…KeepsSanitizedBodyWithinCeilingInMemory` 绿。真要让测试脱离 128 MiB 留白，正确做法是给
  `MinFreeBytes` 加一个包级 seam（生产值不变），不是 `t.Skip`、也不是缩 body。另两项前置同样要说清：
  `disk_cache_max_size_mb` 被管理员设成 0（后台「性能设置」可改，默认 1024）时，
  `validateRequiredDiskBodyStorageOptions` 直接判容量不足，探针实测返回
  `required disk body storage capacity exhausted` 且 `IsRequestBodyStorageError=true` → 入口 507，
  而第 16 轮之前这类 body 是在内存里成功的。还有数据驻留口径的变化：磁盘缓存**关闭**的部署
  现在也会把请求体原文写进缓存目录（`0600`，请求结束由 `middleware/body_cleanup.go` 关闭删除；
  异常残留只在 `main.go:437` 启动时清扫，或 `controller/performance.go:146` 人工触发），
  对「刻意不落盘」的部署这是新增的磁盘驻留，已写进 CHANGELOG。
- 507 只覆盖对**已缓存 body** 的存储操作（读缓存文件、Seek、重写）；第一次
  `GetBodyStorage` 仍可能在读客户端正文，其失败按 400。客户端取消不按 507。
- 内存分支清洗失败**不**置扫描完成标记（旧 storage 未被销毁，后续入口应重试），落盘分支失败
  置标记（原文件已 unlink，不可恢复）；两条路径的差别是有意的，写在代码注释里。
- compaction 缩减的流式清洗只保证喂给缩减器的字节没有 NUL；缩减结果若是重新序列化的 JSON，
  仍会被后续入口再扫一遍（该点不置扫描完成标记），所以这条路径每请求最多两次 body 扫描。
  compaction 的 32 MiB 缩减阈值与单 item 上限按清洗后的字节计：高 NUL 占比的 body 可能因
  清洗变长提前进入缩减甚至被截断，单 item 清洗后超过 32 MiB 时报 413 `input item exceeds
  the allowed size`（lane C 实测 11 MiB 全 raw NUL 的单 item 清洗后 34,603,008 字节 → 413）。
- kling / jimeng 的适配器中间件挂在 `TokenAuth` 之前，清洗也在鉴权之前执行：未鉴权的请求
  同样会先读 body 进 storage，体积超限或存储故障时会先拿到 413/507 而不是 401；只在异常
  请求上发生，未改路由顺序。
- 落盘重写会先关闭旧 storage 再写新文件，依赖「unlink 之后已打开的 FD 仍可读」：
  macOS 实测通过并有真实 `diskStorage` 测试，Linux 同为 POSIX 语义（推断）。Windows 上
  Go 的 `syscall.Open` 不带 `FILE_SHARE_DELETE`（1.27.5 源码第 395 行），早期 unlink 会
  失败，所以 reader 关闭后按原路径补删一次；该补删在 POSIX 上只拿到 ENOENT，本机只能
  靠接缝断言调用与顺序，无法验证 Windows 上的实际效果。CI 口径：网关根模块的 Go 测试
  作业（`repo-gates.yml`、`pr-check.yml`）都在 ubuntu-latest；`desktop-build.yml` 会在
  windows-2022 与 macos-15-intel 上跑 `go vet` / `go test`，但工作目录是 `desktop/mygo-app`
  这个独立模块，覆盖不到 `common`/`middleware`（它的 `paths` 含 `**/*.go`，本补丁会触发该
  作业）；`release.yml` 的 windows-latest 只构建不跑测试。桌面 sidecar 在 Windows 上运行的
  就是这份根模块代码，所以补删路径在真机上会被走到，只是没有 CI 断言。
  重写失败的请求已 abort，失败后原 body 不再可读，靠扫描完成标记阻止后续入口重跑。
- 配额/留白判定依赖缓存卷可用空间：可用空间不足 128 MiB 时命中「预留不足」而不是
  「容量不足」，两者入口都归 507。128 MiB 留白取值直接沿用 Codex opaque replay
  入口的常量，未按磁盘容量做评估。
- 缺省 Content-Type 的 JSON 判定跳过前导空白直到第一个非空白字节或 EOF（无固定窗口）；
  纯空白 body 按非 JSON 处理，且不置扫描完成标记：同一请求在 Distribute、GetAndValidateRequest
  （Claude 再加 GetAndValidateClaudeRequest）各判一次，纯空白 body 每个入口各读尽一次，最多 2–3 次
  全量读（与 body 大小同阶，有界）。
- 落盘 body 含 NUL 文本（raw 或活动转义）都会重写，包括只含活动转义的情况（第 13 轮修正：
  此前按「只含转义就不改写」跳过，导致解码后的 U+0000 原样送到上游，Anthropic 一类
  上游报 `Prompt text cannot contain a NUL`）。代价是这种等长 body 也每次多一次磁盘到磁盘
  拷贝，并受磁盘缓存配额与 128 MiB 留白约束：缓存卷可用空间不足「body 大小 + 128 MiB」或
  `MaxSizeMB` 容不下新增那份时按 507 失败（不静默透传，否则上游仍会拒）。
- Codex opaque 回放 body 若只含活动转义也会在其 ingress 被字节级改写（此时
  `HasOpaqueEncryptedContent` 尚未可知）：opaque 值通常是 base64/JWE，不含反斜杠，不受影响；
  若是含 `\u0000` 转义的 JSON 对象，按与内存 body 相同的 U+FFFD 语义生效。
- Responses WebSocket（两处 `GET /v1/responses`）是 fail-closed 的 501（
  `controller.RelayResponsesWebSocketNotSupported`），不读 body，NUL 清洗不适用；
  `/v1/realtime` WS 握手前的 HTTP body 经 `Distribute` 清洗，升级后的 WS 帧不经本清洗。
- `ProbeTopLevelStringFields` / `ScanResponsesRequestMetadata` 对控制字符的严格性
  保持不变：它由差分矩阵与「探测必须与结构化解码同口径」的测试钉住，本补丁选择
  在它们之前清洗，而不是放宽扫描器。
- `controller.Relay` 的三处 body 存储错误已归 507；`relay/*_handler.go` 等地方直接调的
  `GetBodyStorage` 失败仍按 400（已带 `ErrRequestBodyStorageUnavailable` 哨兵，改归类是
  各 handler 自己的事）；`UnmarshalBodyReusable` 直接读 body 的其他入口（如
  `controller/search_native.go`、playground 的 `OpenAIDatasets`）未纳入本补丁范围。
- 既有缺陷（与本补丁无关，未在此修）：`KlingRequestConvert` / `JimengRequestConvert` 改写请求后
  只更新 `c.Request.Body` 与 `common.KeyRequestBody`，不更新 `common.KeyBodyStorage`；而
  `controller.RelayTask` 会用 `common.GetBodyStorage(c)` 回填 `c.Request.Body`，于是适配器合成的
  unified body 被缓存里的原始 body 盖掉。在 `510ec4ba8`（基线）与 `afb96f59d`（本分支）上分别跑
  同一条探针（`/kling/v1/videos/text2video`，下游按 RelayTask 的方式取 body）：两侧缓存里都是
  `{"model_name":"kling-v1","prompt":"hello"}`、`Request.Body` 才是含 `metadata` 的改写结果，
  说明本补丁没有改变这个行为，问题在基线上就已存在。要修得动适配器与任务中继的 body 归属，另开单子。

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
- 评审者做故障注入的还原动作（`git checkout -- <文件>`）和作者的未提交编辑共用同一工作树时，
  还原会静默冲掉作者的改动。约定：被评稿冻结提交号后，评审者一律另建 `git worktree add --detach`
  的独立检出；作者在不同工作树改稿，两边互不写入。
- 新一轮加的测试不能顶掉上一轮的钉：本轮把两条绝对断言换成新用例后，注入「`finish`
  丢掉未闭合反斜杠」五包全绿——差分测试两侧共用 `finish()`，抓不到自己人。删测试要么
  写明等价替代，要么别删。
- 容量口径要按实测写文档：`MaxDiskBytes = max(配置上限, 清洗后长度)` 配 `MinFreeBytes: 0`
  被写成「不会绕过限额」，方向正好相反；配置上限、留白、以及「旧文件已 unlink 但块
  仍占用」这三件事都得用一条真实 storage 的测试钉住。
