# CR：主线待开发小项收口（2026-12-31）

- 分支 `chore/dev-backlog-20261231`，基线 `510ec4ba8`（`origin/dev`，即 tag `v1.4.0`）。
- 范围口径：只做「不依赖产品拍板、不需要真实渠道凭据、可在本地门禁验证」的小项。
  设计稿阶段二、会话缓存看板这类要先过评审门槛的，以及发布、推送、现网开关不在本轮。
- 工作树 `~/new-api-worktrees/dev-backlog-1231`（新独立检出，不碰主检出）。新工作树未装
  前端依赖，`web/classic` 需先 `bun install` 才能跑 lint/test:node/i18n 门禁。

## 提交与验证

| 提交 | 主题 | 关键验证（退出码） |
| --- | --- | --- |
| `bd203abd9` | `max_prompt_tokens` 保存期值域校验；字段注释按代码更正 | 先红（undefined）后绿；摘掉 `validateChannelOtherSettings` 里的调用后接线用例转红（1），还原后 `go test ./controller ./dto` 绿（0） |
| `07c95d25c` | 错误文案回显的查询按 URL 编码形态剥离 | `go test ./service/search` 先红（5 条编码用例，1）后绿（0），整包 1.011s |
| `6de6e5001` | 影子路由的对比选型不再写跳过计数与失败原因 | `go test ./model ./service ./controller ./constant` 全绿（37.796s / 38.859s / 36.979s / 0.031s）；把抑制开关短路为 false 后两条用例转红（1） |
| `31bd7bbab` | 按语义命名「单值凭据头」清单 | `go build ./setting/...`（0）、`go test ./setting/...` 10 包（0） |
| `71276a512` | 请求日志头审计值去控制字符并设长度上限 | `go test ./service` 全绿（34.131s） |
| `1580ee565` | 来源迁移完成后回收断点游标 | 完成路径用例先红（游标行仍为 1）后绿；`go test ./model` 全绿（21.033s） |
| `4838a4380` | classic 能力面板枚举可翻译、智能展开补 `max_prompt_tokens`、清除观测加 pending 与异常 | `bun run lint`（0）、`bun test` 295 pass / 0 fail、`i18n:coverage`（0）、`i18n:complete`（0）、`bun run build`（0，41.85s） |
| `6e386468a` | `max_prompt_tokens` 的路由层集成用例 | 估算从 250 扰动到 50 后转红（1，返回限额渠道 20810），还原后绿（0） |
| `c59068fc9` | 修稳令牌配额缓存用例的 goroutine panic 与超时预算（满载 `./...` 暴露的既有 flaky） | `go test ./model -run TokenQuota`（0）；期望值改成 1200 后转红且不再 panic（1），还原后绿 |

## 满载门禁里暴露的既有 flaky

首轮 `go test ./...`：70 包 ok，两处失败。

- 根包 `[setup failed]`：`main.go:45` 嵌入 `all:web/default/dist`，新工作树未构建
  web/default 产物。CI 会先构建前端，故非缺陷；基线分支同 profile 同样失败（71 包 ok +
  同一处 setup failed），可确认与本分支改动无关。
- `model` 包 `TestIncreaseTokenQuotaUpdatesCacheAfterDBWrite`：先 "Condition never
  satisfied"，随后 `common.RDB.HGet` nil 解引用 panic 打断测试二进制。机制见 `c59068fc9`
  提交信息：`require.Eventually` 的条件跑在独立 goroutine，deadline 之后仍可能补跑一次，
  那时用例的 cleanup 已把 `common.RDB` 还原为 nil（TestMain 以 `RedisEnabled=false` 启动），
  条件里既解引用又 `require`。属负载相关 flaky（单跑、整包复跑均绿），不是本分支引入；
  按「定位原因而不是重跑盖过去」修稳，窗口从 1 秒放宽到 3 秒。

修稳后复跑 `go test ./... -count=1`：71 包 ok，唯一失败仍是根包 `[setup failed]`
（同一个缺 `web/default/dist` 的环境原因），令牌配额用例不再复现。
首轮为 70 包 ok + 上述两处失败；基线分支同 profile 为 71 包 ok + 同一处 setup failed。

## 核对后推翻或改判的两条既有记录

1. `CR-RELEASE-REVIEW-2026-12-10` §P3 写「能力面板仅对渠道类型 [1,3,57] 显示（后端解析
   覆盖全部类型），两前端已分叉」。核对 `web/default/src/features/channels/components/drawers/channel-mutate-drawer.tsx:3531`
   后不成立：default 同样把清理开关与能力面板整段圈在 `currentType === 1 || 3 || 57` 内，
   与 classic 的 `capabilityPanelEnabled` 加 JSX 门等价。两端一致，故是否对所有渠道类型
   放开属产品口径，本轮不改。
2. `CR-CODEX-HEADER-PASSTHROUGH-PHASE1-2026-12-20` §遗留 写「渠道测试入口的敏感头清单与
   `relaycommon.IsCredentialHeader` 是两份拷贝」。两处不是同一策略：
   `relay/common/header_credentials.go` 管「不得把调用方的凭据复制进上游请求」（含 `cookie`、
   `api-key`），`setting/model_setting/claude.go` 那份管「值是单个凭据而非列表，合并必须整体
   替换」（不含 `cookie`，cookie 正是要按对合并的列表）。合并会改掉合并行为，因此改为按语义
   重命名并在注释里互指，不动取值。

## 保留与未覆盖

- `X-Codex-Beta-Features` 仍由 OpenAI 适配器直连转发（`relay/channel/openai/adaptor.go:599`），
  不经三档模式与来源校验。要收口得让适配器拿到透传档位：`relay/*` 取 `service` 有依赖环风险
  （本仓已有双哨兵因依赖环共存的先例），且 `none` 档停发这个头会改变 remote compaction v2
  的出站行为，需要真实上游验收。属另一工单，不在本轮。
- classic 的枚举文案与清除按钮未做浏览器验收（本轮只到 lint/test/build 门禁），classic
  组件级（事件级）测试缺口按仓库既有取舍保持原样，只补了纯映射模块的测试。
- 影子路由的修复只到选型层与单元层，未做「开着 `CHANNEL_ROUTING_SHADOW_ENABLED` 部署并核对
  看板计数」的端到端观测。
- 查询回显剥离仍不覆盖「只做了部分编码」的形态（空格原样、非 ASCII 转义或反之），按单词
  逐个转义去匹配会连普通词一起删掉，留口不猜。
- 音频转写/翻译的时长估算（约每分钟 1000 tokens）会参与 `max_prompt_tokens` 判定：注释已改为
  与代码一致并写明「这是守卫在生效」。是否让音频类请求豁免该上限需要产品口径，未改行为。

## 可复用经验

- 同一名字的 map 不等于同一策略。两处都叫 `credentialHeaderNames` 的清单成员不同、回答的问题
  不同；判「重复实现」要看到取值集合与语义，不能只看名字和交集。
- 新工作树先装依赖再跑前端门禁。未装 `node_modules` 时 `prettier`/`eslint` 是 command not
  found（退出码 127），而 `i18nCoverageGate` 会把 7 个语言全报缺失——这些是环境噪声，
  会被误读成改动引入了回归。
- 反向验证要扰动到断言真正依赖的那个值。「摘掉调用」证明接线，「把估算降到阈值以下」证明
  用例不是空转；两者的红都必须只红在该红的条目上。
- 门禁类修复优先复用同文件已有的隔离思路。影子选型早有「每条路径独立错误槽」的注释与做法，
  把「结论是否被采纳」显式交给回调，比在记录器里加特判更难走样。
- `require.Eventually` 的条件里不要 `require`、不要解引用包级单例：deadline 之后那次补跑
  可能落在 `t.Cleanup` 之后，把一次超时升级成整包 panic，反而看不出是哪个用例失败。
