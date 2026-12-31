# CR-CLAUDE-USAGE-CACHE-DEDUPE-2026-12-25：Anthropic 兼容上游缓存段重复计费

范围：渠道级 `claude_usage_cache_scope` 声明、Claude/AWS 响应 usage 入库点归一化、
日志取证。提交 `6cf10e0c4`（分支 `MisonL/usage-cache-dedupe`，底 `49011eeb3`）。
本轮按 owner 要求只改代码与测试：未 push、未出镜像、未部署、未重启容器，未改
任何生产渠道配置（含 217）。

## 1 问题与证据

| 项 | 内容 |
| --- | --- |
| 现象 | 渠道 217（api.tokenrouter.com，`deepseek/deepseek-v4.1-flash-1214-free`）命中缓存时，客户端 `prompt_tokens` 约为真实上下文 2 倍，计费同步放大 |
| 机制 | Anthropic 规范定义 `usage.input_tokens` 不含 `cache_read_input_tokens` / `cache_creation_input_tokens`；网关按此在 `buildOpenAIStyleUsageFromClaudeUsage` 无条件再加一次缓存段，`service/text_quota.go` 的 anthropic 语义分支也不从基数中扣缓存 |
| 上游事实 | 该上游把缓存折进 `input_tokens` 又单列 `cache_read_input_tokens`（生产日志行 6663181：prompt 321,322 / cache 320,512，dsh 侧收到 prompt 641,834） |
| 账单证据 | 行 6874471 按 tiered 表达式 `off_peak = (p*0.15 + c*0.60 + cr*0.003)/2` 算得 27687 = 实收；按规范口径 p 应为 102,260、quota 约 8065，超收约 3.4 倍 |
| 复现状态 | 12-25 探测未复现，原因是选路迁移（217 大缓存行 28637 → 3634 → 15，211 升到 43607 → 67088），不是缺陷已消失：12-24 19:39 仍有行 6874471 |

## 2 接手底数核对（与交接说明不一致）

交接邮件写「`cd36a16aa` 已核是祖先」，实测不成立：

```
git -C /Volumes/GLOWAY/code/new-api/amphipod merge-base --is-ancestor cd36a16aa dev
cd36a16aa NOT ancestor of dev
git rev-list --left-right --count cd36a16aa...dev   -> 124   85
git rev-list --left-right --count cd36a16aa...origin/dev -> 124  36
git branch -r --contains 93054bb11                  -> 空（未推送）
```

`cd36a16aa` 是 2026-12-18 的 `Merge pull request #31 from MisonL/dev`，属发布线，
与 dev 各自向前。因此本轮不用那个工作树继续改，而是按仓库评审口径在冻结底
`49011eeb3`（dev HEAD）上另开工作树 `/Volumes/GLOWAY/code/new-api/usage-cache-dedupe`
重做，amphipod 原样保留。

重做的三条理由：

1. 归一化点太靠后。原补丁在 `HandleStreamFinalResponse` / `HandleClaudeResponseData`
   末端扣减，而 `RelayFormatClaude` 非流式分支是 `responseData = data`（上游原始
   body 直接下发），流式 `message_delta` 的补写又只在字段缺失时写入
   （`setMessageDeltaUsageInt` 不覆盖已有值）。结果是 Anthropic 格式客户端仍读到
   翻倍的 `input_tokens`，只有网关日志与账单被修正——「响应变了、账单没变」的反面。
2. 扣减范围过宽。原实现无条件扣 `cache_read + cache_creation`，但只有 cache_read
   是否折入有实测证据；上游没折 cache_creation 时一起扣会把真实新输入算少。
3. `TotalTokens` 与 `PromptTokens` 的钳位不同步：clamp 到 0 时仍按整段 overlap 减
   total，input 与 total 口径分叉。

## 3 现行口径

| 决策 | 内容 | 依据 |
| --- | --- | --- |
| 声明而非猜测 | `other_settings.claude_usage_cache_scope` 取 `cache_read` / `cache_read_and_creation`，留空不判重 | 布尔无法表达折进了哪几组缓存；非法值保存期报错、运行期按未声明处理并记日志 |
| 入库点单点归一化 | `FormatClaudeResponseInfo` 的 message_start / message_delta 赋值处、`HandleClaudeResponseData` 各扣一次 | 计费、日志、OpenAI 转换、原生 Claude payload 四条出口同源；message_delta 未报 input 时不再扣，避免同一笔缓存扣两遍 |
| 与加回口径复用同一函数 | 扣减量走 `cacheCreationTokensForOpenAIUsage` | 「加回多少」与「扣回多少」必须一致，否则 5m/1h 拆分缺失时两处取到不同聚合值 |
| 客户端可见值同步 | 流式改写 `message_start` / `message_delta` 的 input_tokens，非流式改写响应体 `usage.input_tokens` | 只改已存在的键，不给上游 body 造字段；钳到 0 也照写 |
| 透传优先 | 全局透传或渠道 `pass_through_body_enabled` 时不改对客 payload，只改计费基数 | 透传契约是「原样交给客户端」，判重不该偷偷改写；这条边界有用例钉住 |
| 举证不改数 | 写日志行 `other.admin_info.claude_usage_cache`（scope_source / shape / action / deduped_tokens），可疑且未声明时按渠道每 10 分钟一条日志 | 自动扣减不可证：见下 |

自动判重为何只到「举证」：设真实上下文 P、缓存段 C、网关估算 E = dP。守规范上游
的超量 `input + C - E = P(1-d)`，已折入上游约为 C。要误判成可疑，需同时满足
`input >= C`（新输入不少于缓存）与 `1 - d >= 0.5`（估算偏低一半以上）。合规上游把
一段长工具输出追加到已缓存前缀后正是这种形状，因此比值判别不能用来扣钱。这条
不是推断：`TestClassifyClaudeCacheShape/合规上游但估算偏低（假阳性风险）` 直接断言
它被判为可疑，扣减仍必须由渠道声明。

## 4 验收记录

命令与退出码（工作树 `/Volumes/GLOWAY/code/new-api/usage-cache-dedupe`）：

```
go test -count=1 ./dto/                                   exit 0
go test -count=1 ./relay/channel/claude/                  exit 0（30 个 RUN，含子用例）
go test -count=1 -timeout 600s -run Claude ./service/     exit 0
go test -count=1 -timeout 900s ./relay/... ./service ./controller ./model ./dto ./common
                                                          wide_exit=0，45 个包 ok，无 FAIL
                                                          （含 relay/channel/aws 3.301s）
gofmt -l <改动的 10 个 Go 文件>                            无输出
```

新增测试 35 个函数：`dto/claude_usage_cache_scope_test.go` 3 个、
`relay/channel/claude/usage_cache_dedupe_test.go` 22 个、
`service/claude_usage_cache_billing_test.go` 7 个、
`web/tests/claudeUsageCacheScopeParity.test.mjs` 3 个（跨语言常量与接线守卫）。
覆盖矩阵：两种上游口径
（守规范 / 已折入）× 冷启动无缓存、部分命中、全命中、含 cache_creation ×
流式与非流式 × `RelayFormatClaude` 与 `RelayFormatOpenAI`，外加透传渠道、
上游自相矛盾钳位、5m/1h 拆分回退、非 Anthropic 渠道形状不受影响。
`go build ./...` 在本工作树因前端产物未构建而失败于 main 包的
`all:web/classic/dist` embed，属工作树现状、与本次改动无关。

### 4.1 标记迁移后的重跑门禁

标记从 `RelayInfo` 挪到 `dto.Usage` 后，按同一口径重跑（括号内为退出码）：

```
go test -count=1 -timeout 300s ./relay/channel/claude/ ./dto/          G1=0
go test -count=1 -timeout 600s -run Claude ./service/                  G2=0
go test -count=1 -timeout 300s -run 'OpenRouter|UsageCache|Claude' ./service/  G3=0
gofmt -l dto relay service controller constant                          G4=0，无输出
node --test web/tests/claudeUsageCacheScopeParity.test.mjs             G5=0，3/3
cd web/classic && bun run test:node                                    G6=0，214/214
node --test web/tests/*.test.mjs                                       G7=0，214/214
cd web/default && bun run build                                        exit 0
rg -l claude_usage_cache_scope web/default/dist                        2 个产物命中
```

`web/default` 没有 `test:node` 脚本，按「构建或 test:node 二选一」取构建；产物里
能 grep 到该键，说明新字段没被生产打包 tree-shake 掉。`web/tests` 全量在本工作树
214 项全绿——评审方用 `git archive` 解出的无依赖检出是 185 项 3 条
`ERR_MODULE_NOT_FOUND`，差异来自这里已 `bun install`，不是代码差异。

故障注入（反向验证）：把 `service/text_quota.go` 的读取点从
`!usage.ClaudeUsageCacheDeduped` 换成按 `ChannelId` 记账的进程内
`map[int]bool`（模拟标记残留到下一次渠道尝试），
`TestOpenRouterClaudeCacheMarkerTravelsWithUsage` 单独运行时在第二次结算处变红
（`expected: 1000, actual: 2000`），还原后与注入前逐字节相同并重新全绿。

计费口径用真实 `PostTextConsumeQuota` + 真实 sqlite 钉住（ModelRatio 1、
CompletionRatio 5、CacheRatio 0.1）：

| 情形 | 入库 input | 实扣 quota |
| --- | --- | --- |
| 守规范上游（input 1000 + cache_read 5000） | 1000 | 2000 |
| 已折入上游经判重后 | 1000 | 2000（逐 quota 相同） |
| 已折入上游未判重 | 6000 | 7000（3.5 倍，差额恰为整段缓存按输入原价） |

`BuildTieredTokenParams` 另钉住阶梯口径：判重后 `p=1000 / cr=5000 / len=6000`，
未判重 `p=6000 / len=11000`，虚高的 `len` 还会把请求推过阶梯边界。

后端反向注入八处，全部如期变红（前端三处见 §5.4，标记迁移那次见 §4.1，合计十二处），还原后 `diff -q` 与备份逐字节一致并重新全绿：

| 注入 | 变红用例 |
| --- | --- |
| 入库点不扣减（`apply` 换成只算不扣） | `TestClaudeCacheScopeReadNormalizesNativeStreamFrames` 等 7 个 |
| 删掉流式帧改写 | 同上 3 个 payload 用例（含钳位为 0 的写入） |
| 删掉非流式响应体改写 | `TestClaudeCacheScopeNonStreamRewritesClaudeBody` |
| 删掉 `AppendClaudeUsageCacheAuditInfo` 接线 | `TestGenerateTextOtherInfoCarriesClaudeUsageCacheAudit` |
| 忽略声明、连 cache_creation 一起扣 | `TestClaudeCacheScopeReadDoesNotDeductCacheCreation` |
| 改成默认开启 | 5 个「默认不改行为」钉子用例（含逐字节不变断言） |
| 去掉 OpenRouter 的「已判重」判定 | `TestOpenRouterClaudeBillingSkipsSecondCacheSubtraction` |
| 去掉归一化后的标记置位（只留读取点） | `TestClaudeCacheScopeReadNormalizesNativeStreamFrames`、`TestClaudeCacheScopeNonStreamRewritesClaudeBody` |

第一轮注入「入库点不扣减」时写成让 `dedupe` 变量未使用，Go 直接编译失败而不是
用例变红——这种红不算反向验证，已改成「只算不扣」重跑，确认是断言失败。

## 5 追加收口（同一轮内做完可优化的部分）

### 5.1 OpenRouter 的二次扣减

`service/text_quota.go` 对 `ChannelTypeOpenRouter` + Claude 语义的 usage 本来就会
从 prompt 里再减一次缓存与缓存写入（它假定该上游的 prompt 已含缓存段）。渠道声明
口径后，响应入口已经把缓存移出 prompt，两处都减会把同一笔缓存扣两遍：prompt 被
夹到 0，从超收翻成漏收。修法是给这笔 usage 记一个「已在入库点判重」的标记
（`dto.Usage.ClaudeUsageCacheDeduped`，仅在实际扣减量 > 0 时置位），OpenRouter 分支
以该标记为准跳过自己的扣减，而不是按渠道类型猜。

标记必须随 usage 走，不能挂在 `RelayInfo` 上：`controller/relay.go:291` 的选渠循环
跨重试复用同一个 `RelayInfo`（它甚至要按轮还原 `relayInfo.IsStream`，因为处理器会改
共享状态）。挂在该结构上的话，上一条已判重渠道的标记会残留到本轮新尝试，让真正需要
按 OpenRouter 口径扣缓存的那条渠道少扣一次——方向从超收翻成漏收，且只在「先命中判重
渠道、再重试到 OpenRouter 渠道」时出现，单渠道测试看不到。首版实现就是这样，已改。

- 生产者侧有独立钉子：`TestClaudeCacheScopeReadNormalizesNativeStreamFrames` 与
  `TestClaudeCacheScopeNonStreamRewritesClaudeBody` 断言标记被置位，开关关闭的用例
  断言未被置位（只看读取点会漏掉接线断裂）。
- 消费者侧：`TestOpenRouterClaudeBillingSkipsSecondCacheSubtraction`（2000，与守规范
  渠道逐 quota 相同）与 `TestOpenRouterClaudeBillingKeepsLegacySubtraction`
  （1000，未声明的现网 OpenRouter 渠道行为不变）。
- 跨尝试泄漏：`TestOpenRouterClaudeCacheMarkerTravelsWithUsage` 用同一条 `RelayInfo`
  跑两次结算——第一次喂带标记的 usage（2000），第二次喂全新未标记 usage（必须仍是
  既有的 1000）。故障注入：把读取点换成按 `ChannelId` 记账的进程内 `map[int]bool`
  （模拟请求级/跨尝试残留的标记），该用例在第 201 行独立变红
  （`expected: 1000, actual: 2000`），另两条只读标记的用例不受该注入影响。

### 5.2 非流式 total_tokens

少数上游在 Claude 形状的响应体里额外回报 `usage.total_tokens`。只改
`input_tokens` 会让客户端看到「input 已扣、total 还是含缓存的旧口径」。现在
`normalizeClaudeNonStreamUsageBody` 在该键存在时一起归一化，不存在时不新增
（`TestClaudeCacheScopeNonStreamDoesNotInventFields` 仍钉住不造字段）。

### 5.3 两前端入口

没有表单入口时启用只能 `PUT /api/channel` 提交整份 settings，而后端按提交内容
重新序列化落库，漏写键会静默清掉其它 other_settings，所以本轮补齐两前端字段：

- classic：`src/helpers/claudeUsageCacheScope.js`（取值表与映射）+
  `EditChannelModal.jsx` 的默认值、解析、异常回退、无 settings 老数据回退、序列化、
  提交前清理、下拉控件共 7 处。
- default：`lib/channel-utils.ts` 取值表 + `lib/channel-form.ts` 的 zod schema、
  默认值、解析、返回、序列化 + `channel-mutate-drawer.tsx` 的下拉控件。
- 两端的「不判重」都用非空哨兵（classic `'default'`、Radix 同样）在 UI 层表示，
  落库前映射回空串：Semi 的 Select 把空串当未选择渲染，Radix 直接禁止空
  `SelectItem` 值，而后端只接受空值 / `cache_read` / `cache_read_and_creation`。
- 语言文件：classic 7 份、default 6 份各手工补 5 条（含带重音的法语、俄语、
  越南语译文），未运行 `i18next-cli extract`。default 侧注意：`bun run i18n:sync`
  会把该语言缺失的既有键用英文占位写进文件，触发翻译完成度门禁（实测在
  fr / ja / ru / vi 各写入 60 条），因此本轮改为手工插入 + 事后 `git checkout` 回退
  该脚本的产物，只保留自己的 5 条（`git diff --numstat` 每份 +5 / -0）。
- web/default 的两处类型坑（都是先红后绿修掉的，记录以免复发）：
  - zod 里写 `.default(...)` 会让 `z.infer` 的输入/输出类型分叉，
    `useForm<ChannelFormValues>` 与 zodResolver 的泛型不再匹配，`tsc -b` 报
    resolver 不兼容。本仓库同类枚举字段的写法是 `z.enum([...]).optional()` +
    在默认值表里给值，按这个来。
  - 把设置值映射成表单哨兵值的 helper 若声明返回 `string`，赋值给枚举字段会报
    `Type 'string' is not assignable to ...`。需要显式建联合类型
    （`ClaudeUsageCacheScopeSettingsValue` / `ClaudeUsageCacheScopeOption`）、给
    `CLAUDE_USAGE_CACHE_SCOPE_OPTIONS` 标类型，并给接收它们的局部变量
    `let claudeUsageCacheScope: ClaudeUsageCacheScopeOption` 加注解——否则 TS 会把
    字面量初始化的 `let` 推成 `string`，`tsc` 仍报同一个错。

前端门禁退出码（改完类型标注后重跑的最终一轮）：

```
web/classic   bun run lint            0
              bun test                0（293 tests / 0 fail）
              bun run test:node       0（含本文件 §5.4 的 3 条守卫）
              bun run i18n:coverage   0
              bun run build           0
              grep claude_usage_cache_scope dist/assets/EditChannelModal-*.js   命中 2
web/default   bun run format:check    0
              bun run lint            0
              bun run typecheck       0
              bun run test            0（369 tests）
              bun run build           0
              grep claude_usage_cache_scope dist/static/js/index.*.js           命中
```

`bun run knip`（web/default）exit 1，报 `Duplicate exports` 于
`channel-utils.ts` 的 `RESPONSES_COMPACT_MODE_*` 等：在主仓 dev 基线（不含本次改动）
上跑同一条命令同样 exit 1，属既有状态；该脚本不在 `repo-gates.yml` 的门禁清单里。

classic 的 `i18n:complete` 与 default 的 `i18n:complete` 首轮 exit 1，根因是
`bun run i18n:sync` 把 fr / ja / ru / vi 里原本缺失的 60 个既有键写成英文占位，触发
翻译完成度门禁。回退 sync 产物、只保留手工插入的 5 条后，两处均 exit 0（翻译完成度
检查由 `node scripts/i18nTranslationCompletenessGate.mjs` 覆盖两个前端，复跑 exit 0）。

### 5.4 跨语言常量与接线守卫
`web/tests/claudeUsageCacheScopeParity.test.mjs` 3 个用例：从
`dto/channel_settings.go` 读常量字符串，断言两前端提供的取值一致；并逐个断言
classic / default 的解析、写入 settings、回到不判重时删键、提交前清理都在（少一条
就会出现「界面上选了、库里没写」或「切回不判重但库里留着旧值」）。

这三条也各自做过反向注入（`hits=` 先确认扰动真的落到了文件上，再看红）：

| 注入 | 变红用例 |
| --- | --- |
| classic 序列化不再写回 settings | classic channel form wires the scope through parse, select and serialize |
| default 序列化不再写回 settingsObj | default channel form maps the select value to the settings value |
| classic 选项值改成 `cache_read_creation` | both frontends use the scope values the Go dto accepts |

头一次注入用了 tab 缩进的匹配串（这两个文件是空格缩进、default 还无分号），
`hits=0` 而测试仍绿——那种绿不算验证，改对匹配串后才拿到预期的红。三处还原后
`diff -q` 与备份一致、守卫重新全绿。

## 6 未覆盖

- 未做真实渠道验收：本轮不许碰生产实例与渠道配置，隔离实例要跑通也需要给某渠道
  开声明，与「不改生产渠道配置」冲突。已覆盖语义与协议层，未覆盖现网真实响应。
- 未做生产日志抽样统计：假阳性的经验比例要从 `logs` 表按渠道聚合
  `shape=inclusive_suspected` 的行数与缓存分布得出，这要读 13000 那套生产库，
  需 owner 授权（只读账号即可）。
- 未跑三库真实环境差异：本轮改动不涉 DDL 与方言 SQL，仅 GORM 无关的纯 Go 计算。
- 前端未做真实浏览器渲染验收：本轮没有可用的管理员会话（不碰 3001 那套现成隔离
  实例的登录态），改用最接近产物的证据——classic 构建产物与 `test:node` 全绿、
  default `bun run build` 退出码 0 且 `dist` 里 grep 到 `claude_usage_cache_scope`
  （证明字段没被生产打包 tree-shake 掉）、两端的 eslint/typecheck 覆盖未定义标识符
  与类型。真机要点是渠道编辑弹窗/抽屉打开后下拉三项可选、保存后重开仍显示已存值、
  切回不判重后 settings 里该键消失。

## 7 上线步骤（写出，未执行，需 owner 批准）

0. 两前端表单字段本轮已补（见 §5.3），发布前只需复跑两前端门禁。
1. 合入 dev 前跑本文件第 4 节命令，并按仓库发布流程过 `make verify-versioning`。
2. 出镜像、在隔离端口 + 隔离库部署新二进制，用一个测试渠道按上游真实端点跑
   冷启动 / 部分命中 / 全命中三组请求，核对日志行 `claude_usage_cache` 与
   `prompt_tokens`。
3. 现网形状已由 owner 用只读账号统计完毕（近 3 天、`logs.type=2`，判据
   `other.usage_semantic='anthropic'` 且 `cache_tokens>0`，其中
   `prompt_tokens >= cache_tokens` 记为 suspected）：

   | 渠道 | rows | claude_cached | suspected | 占比 |
   | --- | --- | --- | --- | --- |
   | 217（api.tokenrouter.com） | 3639 | 3269 | 3230 | 98.8% |
   | 205（api.tokenrouter.com） | 3657 | 3279 | 3229 | 98.5% |
   | 211（magpie-local） | 95202 | 84663 | 1805 | 2.1% |
   | 222 | 37882 | 16 | 16 | 0.04% |

   读法：217 / 205 几乎全是已折入形状，211 基本守规范。211 上仍有 1805 行落在
   suspected —— 这正是 §3 那条「比值判别不能用来扣钱」的经验量级：真按比值自动扣，
   3 天会在一条合规渠道上误判 1805 笔。默认留空 + 渠道显式声明因此成立。
4. 启用前必须先做 settings 原值留档与回读比对，这是硬前置，不是「已知风险」：
   后端 `controller/channel.go:603 validateChannelOtherSettings` 会把提交上来的
   整份 `settings` 归一化后重新序列化落库，没写进去的键会被静默清掉；两前端解析
   渠道既有 `settings` 失败时又都退回 `{}` 继续提交（见 §8）。因此给某渠道写声明
   之前，先用只读账号导出原值并留档：

   ```sql
   SELECT id, other FROM channels WHERE id IN (217, 205);
   ```

   把结果连列名一起存成文件，记下每行的键集合。保存声明后立刻用同一条 SELECT 回读，
   逐键比对键集合，缺键就按留档回填，再复跑一次回读确认。现网这几条渠道当前带着
   `responses_remote_compaction_first_data_timeout_seconds`（211 为空），被清掉就会
   回退到默认超时口径，表面上看不出来。改完仍要按仓库口径刷新渠道缓存，否则运行期
   读到的还是旧 settings。
5. 给 217 / 205 写声明（`cache_read` 或 `cache_read_and_creation`，按 §3 的形状再定），
   观察一段窗口内的 `quota`、`dsh` 侧上下文与上游账单；222 当前无可判定的缓存行，
   保持留空。
6. 回滚：清空该渠道 `claude_usage_cache_scope` 即恢复旧行为（无库表迁移、无缓存
   结构变更）；渠道缓存未开内存缓存时改库即生效，否则按仓库口径刷新渠道缓存。
   若第 4 步的留档显示回读缺键，回滚时按留档整份写回，不要只清这个键。

## 8 保留项

- `NormalizeClaudeUsageCacheScope` 的报错把渠道写入的原值回显出来（`%q` 会转义控制
  字符，不能伪造日志行，但长度不设上限）。同一个 `validateChannelOtherSettings`
  里 `settings` JSON 解析失败的分支也是原样回显 `err.Error()`，本轮跟了这个既有
  口径，没单独加截断；要收紧应连同那条一起改，不属本次范围。owner 判定：控制字符
  已转义、只对管理员可见，风险低，本轮登记不改；将来收紧必须两条一起加长度上限，
  别只改一半。
- 两前端组装 `settings` 时都从渠道现有 JSON 起步再增删键，因此本次字段不会被
  白名单漏掉；但同一个函数里 `JSON.parse` 失败会退回 `{}` 继续提交，等于静默清掉
  该渠道其它设置。这是既有行为，本次沿用未改。owner 判定：它正好挡住启用这一步，
  因此已升级为 §7 第 4 条上线前置动作（改渠道前导出 `channels.other` 原值、保存后
  回读逐键比对、缺键回填），不再只作已知项登记。
- 上游 `input_tokens` 与 `total_tokens` 之外的自定义用量字段不在改写范围；若某
  上游另有合计字段，需要按渠道再补口径。
- 举证阈值 50% 是本轮拍的常数，`claudeCacheShapeOvershootPercent` 未做全局配置。
- `clearCachedHomePageContent` 等首页性能轮遗留项见
  `CR-HOME-LOAD-PERF-2026-12-24.md`，与本文件无关。

## 2026-12-31 合并 dev 的处理记录（本会话补，非原开发会话）

PR 合并前 dev 已前进到 v1.4.0 之后的提交，本分支两次并入 dev，冲突与处置如下。

- `constant/context_key.go`：两侧在同一位置各加了一个 `const` 块（本分支的 Claude usage
  观测键、dev 侧的 `ContextKeyStreamKeepAlivePingBytes`），属并列新增，两块都保留，
  `go build ./constant` 通过。
- `docs/reviews/README.md`：dev 侧回填了索引行，本分支新增本 CR 的索引行，同一节同表，
  两侧都保留；逐份 basename 比对索引缺口为 0。
- 合并后 `make verify-versioning` 通过（版本清单一致、CHANGELOG 结构有效）。
- 未改任何功能代码；本分支的验证仍按上文记录，CI 门禁以 PR 运行为准。
