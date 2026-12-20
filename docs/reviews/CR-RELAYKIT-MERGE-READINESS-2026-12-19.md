# CR: relaykit 迁移分支与最新 dev 的合并就绪核验

采样时间：2026-12-19。分支：`feat/relaykit-migration`（worktree `/Volumes/GLOWAY/code/new-api/relaykit-migration`）。
基线：dev `7f5a49e17`；本轮同步到的 dev：`origin/dev` `af77e5800`（比基线多 39 个提交）；核验提交后 dev 持续被并行会话推进，先后以 `a530a6da6`、`d6f6ea5a9`、`15e98c324`、`354b2ebaa` 四次合并追平（见 §二、§五）。
目的：把分支同步到最新 dev，确认「文本可合并且编译、测试、门禁全绿」，把迁移从「分支内自洽」推进到「可交付」。

## 一、差集与重叠面

- `git diff --name-only 7f5a49e17..origin/dev` = 222 个文件；与本分支改动面（`7f5a49e17..5381fec4c`）重叠 7 个文件：`controller/relay.go`、`docs/reviews/README.md`、`go.mod`、`middleware/auth.go`、`relay/channel/claude/relay-claude.go`、`relay/common/relay_info.go`、`service/billing.go`。
- dev 未触碰 `relaykit/` 目录（迁移新增的独立 module 全部保持本地版本）。
- 本分支未触碰 `web/`（`git diff --name-only 7f5a49e17..5381fec4c -- web/` = 0），前端合并风险全部来自 dev 自身改动，由 dev 的既有 CI 覆盖。

## 二、预检与合并

- 预检：`git merge-tree --write-tree HEAD origin/dev` 退出码 0（无冲突），输出合并树 `cedf0a2b…`。
- 实际合并：分支上 `git merge --no-edit origin/dev` 生成合并提交 `fe5e6a27f`，文本层面无冲突标记。
- 追平最新 dev：核验文档提交之后，dev 前进 1 条纯文档提交 `a6e548e12`（`docs(spec)`，新增 spec 文件 256 行，与本分支改动面零重叠）；`git merge --no-ff dev` 生成 `a530a6da6`，`git diff HEAD^1 HEAD --stat` 只含该新增文件，无代码变化，不需要复跑代码验证。
- 二次追平（同日，并行会话仍在推进 dev）：本地 `dev` 新增 6 条 `docs(spec)` 提交（把 `a6e548e12` 的 Codex 头透传设计稿扩到 358+/134−），`origin/dev` 另有 2 条提交（新增/修订 `docs/reviews/CR-PROD-UPGRADE-V1.3.0-2026-12-19.md`）。分别以 `d6f6ea5a9`、`15e98c324` 合入，两次 `git diff HEAD^1 HEAD --stat` 都只含上述文档文件，无代码变化；合入后 `dev` 与 `origin/dev` 均为 HEAD 祖先，合并后 `GOWORK=off go build ./...` 再次 exit 0。
- 三次追平（并行会话把同一批 spec 提交**改写**了：标题相同、SHA 全变，`d95d59fec` 不再是 `dev` 的祖先）。此时 `git merge-tree --write-tree HEAD origin/dev` 退出码 1，冲突仅 `docs/superpowers/specs/2026-12-19-codex-header-passthrough-mode-design.md` 一个文档文件——同一份设计稿的改写版本 vs 分支上已并入的旧版本。处置：`git merge --no-ff dev` 后 `git restore --source=MERGE_HEAD --worktree -- <该文件>` 取 dev 版本（该文件在本分支从未被自有提交改动，只由合并带入），`git add` 后 `git commit --no-edit` 生成合并提交 `354b2ebaa`；解决后 `git diff dev -- <该文件>` 为 0 行差异，`git merge-tree --write-tree HEAD origin/dev` 退出码回到 0，`GOWORK=off go build ./...` exit 0。
- **结论：与 dev 的可合并性要在提 PR 前用 `git merge-tree --write-tree HEAD origin/dev` 再预检一次**——dev 在持续移动，本节的「已同步」是 2026-12-19 15:2x 采样时刻的状态；分支相对 `origin/dev` 领先 42 个提交（36 自有与合并 + 6 条随 dev 带入）。
  2026-12-19 22:4x 复核：`git rev-list --left-right --count origin/dev...HEAD` = `4 50`，即 origin/dev 另有 4 个提交不在本分支、分支领先 50 个提交；`git merge-base --is-ancestor origin/dev HEAD` 退非 0，`git merge-tree --write-tree origin/dev HEAD` 仍 exit 0（可合并性未变）。
  2026-12-20 复核（采样点：分支 HEAD `af4bccd5a`）：`git rev-list --left-right --count origin/dev...HEAD` = `4 53`，即 origin/dev 另有 4 个提交不在本分支、分支领先 53 个提交。该数字随分支新增提交同步 +1，合并前以实测为准。
  2026-12-20 第 3 轮评审后复核（采样点：分支 HEAD `4afd2c08e`）：`git rev-list --left-right --count origin/dev...HEAD` = `4 61`，即 origin/dev 另有 4 个提交不在本分支、分支领先 61 个提交；`git merge-base --is-ancestor origin/dev HEAD` 退非 0，`git merge-tree --write-tree origin/dev HEAD` 仍 exit 0（输出合并树 `8e91aceaf…`），可合并性未变。
  2026-12-20 第 3 轮收口复核（采样点：分支 HEAD `c5f8604f1`）：`git rev-list --left-right --count origin/dev...HEAD` = `4 67`，即 origin/dev 另有 4 个提交不在本分支、分支领先 67 个提交。该数字随分支新增提交同步 +1，合并前以实测为准。
  2026-12-20 第 4 轮独立复评后收口复核（采样点：分支 HEAD `8ef97c18c`）：`git rev-list --left-right --count origin/dev...HEAD` = `4 78`，即 origin/dev 另有 4 个提交不在本分支、分支领先 78 个提交；`git merge-base --is-ancestor origin/dev HEAD` 退非 0，`git merge-tree --write-tree origin/dev HEAD` 仍 exit 0（输出合并树 `098349732…`），可合并性未变。
  2026-12-20 第 5 轮独立复评修复后收口复核（采样点：分支 HEAD `6837e90f3`）：`git rev-list --left-right --count origin/dev...HEAD` = `15 81`，即 origin/dev 另有 15 个提交不在本分支（两次采样之间 dev 前进 11 个：PR #32 内置搜索阶段 5 收尾与 PR #33 classic 搜索设置页，含其文档提交）、分支领先 81 个提交；`git merge-base --is-ancestor origin/dev HEAD` 退非 0，`git merge-tree --write-tree origin/dev HEAD` 仍 exit 0（合并树 `4f1efe141…`），文本合并仍干净。新增的 dev Go 文件（`service/search/*`、`setting/operation_setting/search.go`）只 import `common`、`service`、`setting/config`、`setting/operation_setting`，不含迁移走的 `types`/`dto` 符号——§三 的 6 文件语义冲突类不扩大；但合并后的构建与全量测试仍需在真正合并时按 §四 重跑一遍（本节数字都是采样点状态）。
  2026-12-20 第 8 轮文字收口核验后复核（采样点：分支 HEAD `c936a0fe6`）：`git rev-list --left-right --count origin/dev...HEAD` = `15 86`，即 origin/dev 另有 15 个提交不在本分支、分支领先 86 个提交；`git merge-base --is-ancestor origin/dev HEAD` 退非 0，`git merge-tree --write-tree origin/dev HEAD` 仍 exit 0（合并树随 dev 移动，采样各时刻的值见各自条目）；期间 origin/dev 停留在 `7835df04d`，未再前进。
  注：merge-tree 哈希随 `origin/dev` 移动而整体变化（上一条的 `098349732…`、第 3 轮系列的 `8e91aceaf…` 等都是各自采样时刻的值，不是可复用常量）。

## 三、真正的冲突：语义合并破编译（6 个 dev 新增文件）

文本合并干净但**编译失败**，原因是 dev 在迁移期间新增的文件仍按**迁移前的宿主布局** import `new-api/types` 与 `new-api/dto`；迁移已把这些符号搬进 relaykit 独立 module，宿主 `types` 包现在只剩 `PriceData`/`GroupRatioInfo`、`Set`、`RWMap`、`SyntheticCompactStateScope`：

| 文件 | 失效符号（迁移后只在 relaykit/types、relaykit/dto） |
| --- | --- |
| `service/search_billing.go` | `types.NewAPIError`、`types.NewError`、`types.ErrorCodeInvalidRequest`、`types.ErrOptionWithSkipRetry` |
| `relay/claude_search_sidecar.go` | `types.NewAPIError`、`types.NewErrorWithStatusCode`、`types.ErrorCodeInvalidRequest`、`types.ErrorCodeDoRequestFailed`、`types.ErrOptionWithSkipRetry`；`dto.ClaudeRequest`、`dto.ClaudeMessage`、`dto.ClaudeToolChoice`、`dto.ProcessTools` |
| `relay/claude_search_sidecar_test.go` | `types.ErrorCodeBadResponseStatusCode`、`types.NewOpenAIError`；`dto.ClaudeRequest`、`dto.ClaudeMessage` |
| `controller/claude_search_sidecar_e2e_test.go` | `types.RelayFormatClaude`；`dto.UserSetting` |
| `service/search_billing_test.go` | `types.ErrorCodeInvalidRequest` |
| `relay/channel/claude/claude_web_search_usage_test.go` | `types.RelayFormat`、`types.RelayFormatClaude`、`types.RelayFormatOpenAI` |

处置：按迁移的既有口径把这 6 个文件的 import 改指 `github.com/QuantumNous/new-api/relaykit/types` 与 `.../relaykit/dto`（宿主 `controller/relay.go`、`relay/common/relay_info.go` 已在合并结果里用 `hosttypes` 别名保留宿主包引用，无需改动），并对这 6 个文件跑 gofmt（`relay/claude_search_sidecar.go` 顺带补齐 dev 原文件遗留的 map 对齐）。修复提交 `e19651dd6`。

补充口径：`dto.ProcessTools` 是迁移期带本地分叉的宿主扩展（现落在 `relaykit/dto`，分叉条目见 `relaykit/LOCAL_PATCHES.md` 的 dto 章节：未知工具类型不再静默丢弃），dev 侧代码按旧宿主路径引用时同样失效——这一条在合并前不可见，只有合并后的编译才能暴露，属于「迁移改了宿主包布局」的必然副作用，不是 dev 的回归。

## 四、验证

| 项 | 命令 | 结果 |
| --- | --- | --- |
| 合并后构建 | `GOWORK=off go build ./...` | exit 0 |
| 静态检查 | `GOWORK=off go vet ./service ./relay/... ./controller ./relay/common` | exit 0 |
| 宿主全量测试 | `GOWORK=off go test -p 2 ./... -count=1` | exit 0，71 个包 ok（迁移后新增搜索相关包，比迁移期多 1）；该轮未带 DSN，三库语义用例走 SQLite 分支（§六 已用真实 MySQL/PG/Redis 补验） |
| 三库语义用例（补验，§六） | `GOWORK=off go test ./common ./model ./controller -count=1 -p 1 -v`（带 DSN） | exit 0，PASS 2044 / SKIP 0 / FAIL 0；无 DSN 对照 SKIP 53，差值逐项对上 |
| relaykit 模块测试 | `GOWORK=off go test -C relaykit ./... -count=1` | exit 0，11 个包 ok |
| 受影响包复跑 | `GOWORK=off go test ./service ./relay/... ./controller ./relay/common -count=1` | exit 0，42 个包 ok |
| 5 个 relaykit 门禁 | citation `--ref 789c97019`、gate-selfcheck、dto-compat `--strict`、doc-structure、c-symbols | 全部 exit 0 |
| Dockerfile 契约 | `node --test scripts/dockerfile-contract.test.mjs` | exit 0 |
| 格式 | `gofmt -l`（6 个改动文件） | 无输出 |
| LOCAL_PATCHES 计数复现 | `diff -rq /tmp/relaykit_pin/relaykit relaykit` | 采样时点为新增 52、改动 34、输出 86 行，与当时 `relaykit/LOCAL_PATCHES.md` 记录一致；2026-12-19 复核随 `P-4.41` 等提交刷新为新增 56、改动 45、输出 101 行，台账第一节已同步 |

测试与门禁在临时 worktree（`/tmp/relaykit-merge-verify`）上跑的是合并后同一棵树：修复提交后的 tree 哈希 `a89c05f0f457ffe5acb97e8f7b0641a108f29669` 与分支 worktree 上的 tree 哈希逐字节相同，即「测过的树＝交付的树」。临时 worktree 与临时分支（`tmp/merge-verify-dev`）已清理：先删掉为编译复制进去的未跟踪 `web/classic/dist`、`web/default/dist`，再 `git worktree remove`（不带 `--force`）与 `git branch -D`；`git worktree list` 只剩主检出、`ai-tools-search` 与本 worktree。

## 五、结论与边界

- 分支已与 dev 同步（采样时 `dev` 与 `origin/dev` 都是 HEAD 祖先，`merge-tree` 预检 exit 0）：合并提交 `fe5e6a27f` + 修复提交 `e19651dd6` + 四次纯文档追平合并 `a530a6da6`（dev 的 spec 新增）、`d6f6ea5a9`（本地 dev 的 6 条 spec 修订）、`15e98c324`（origin/dev 的 2 条 v1.3.0 升级 CR 提交）、`354b2ebaa`（dev 改写 spec 提交后的冲突解决：该文件取 dev 版本）；合并后构建、静态检查、宿主与 relaykit 全量测试、5 个门禁、Dockerfile 契约、gofmt 全绿；分叉期间 dev 引入的 6 处宿主布局失效已按迁移口径修完。四次追平都只带入/改动文档文件，未改变上述验证所覆盖的代码。
- 阶段 0 遗留的三库语义缺口已补齐：在一次性真实 MySQL 8.4 / PostgreSQL 15 / Redis 7 上，`common`+`model`+`controller` 的门控用例全部执行并通过（PASS 2044 / SKIP 0 / FAIL 0，全仓 71 包 ok），同一命令清空 DSN 后为 SKIP 53（§六）。
- 边界：**未 push、未合并到 dev、未发布、未动生产**；本轮只在本地分支上做合并与验证。前端零改动，dev 自带的前端变更由 dev 的 CI 覆盖。
- 建议的交付路径（待人执行）：push `feat/relaykit-migration` → 提 PR 到 dev → 等 `repo-gates.yml`（两前端 lint/typecheck/build/单测 + classic eslint/i18n）→ 评审 → 合并。回滚路径：revert 合并提交 `fe5e6a27f`（单点可逆，迁移提交本身未改任何既有公开行为）。
- 官方 Claude/Gemini 端点的 200 验收仍为保留项（无资源，见 `CR-RELAYKIT-STAGE6-REALCHANNEL-2026-12-19.md` §六–§九）；阶段 7（上游重钉 `6e40d9a63`）按设计稿 D1 不在本方案内。

## 六、三库语义用例补验（MySQL 8.4 + PostgreSQL 15 + Redis 7）

阶段 0 记录「47 个三库语义用例因未配置 MySQL/PostgreSQL DSN 而跳过」，本 CR §四 的宿主全量测试同样未带 DSN——`common`/`model`/`controller` 里的三库门控用例全部走 SQLite 分支。本节用一次性本地库把这批用例真正跑起来。

环境（一次性容器，仅本机回环端口，采样 2026-12-19 14:20–14:40）：

- MySQL 8.4 `relaykit-3db-mysql` → `127.0.0.1:13412`，库 `newapi_test`（主）、`newapi_ctrl`（controller 专用空库）
- PostgreSQL 15 `relaykit-3db-pg` → `127.0.0.1:15442`，库 `newapi_test_pg`、`newapi_test_pg_log`、`newapi_ctrl_pg`
- Redis 7 `relaykit-3db-redis` → `127.0.0.1:16390`（`requirepass`）
- 随机口令只写进 600 权限的 `/tmp/relaykit-3db.env`，不进命令行、不进仓库；三份测试日志按口令与 DSN 片段 grep 均 0 命中。

用到的环境变量（全部是仓库既有测试约定，本节未改任何代码）：`NEW_API_TEST_MYSQL_DSN`（14 处读取）、`NEW_API_POSTGRES_TEST_DSN` 与 `NEW_API_TEST_POSTGRES_DSN`（**PG 主 DSN 在基线 `7f5a49e17` 就存在两种拼写**，前者被 `model/channel_sequence_postgres_test.go` 读取、后者被 `model/migration_lock_postgres_test.go` 等 4 处读取，非迁移引入）、`NEW_API_TEST_POSTGRES_LOG_DSN`、`TEST_MYSQL_DSN`、`TEST_POSTGRES_DSN`、`NEW_API_REDIS_TEST_ADDR`、`NEW_API_REDIS_TEST_PASSWORD`。

| 场景 | 命令 | 结果 |
| --- | --- | --- |
| 带 DSN（三包，逐用例） | `GOWORK=off go test ./common ./model ./controller -count=1 -p 1 -v` | exit 0，`--- PASS` 2044、`--- SKIP` 0、`--- FAIL` 0（common 4.1s、model 85.8s、controller 47.0s） |
| 无 DSN 对照（同一命令、清空上述变量） | 同上 | exit 0，`--- PASS` 1991、`--- SKIP` 53、`--- FAIL` 0 |
| 带 DSN（宿主全量） | `GOWORK=off go test -p 2 ./... -count=1` | exit 0，71 个包 ok，FAIL 0；`NEW_API_TEST_SKIP_COUNT_FILE` 无写入（skip 计数 0） |

计数口径：PASS/SKIP/FAIL 为 `-v` 输出中**顶层** `--- PASS:` / `--- SKIP:` / `--- FAIL:` 行数（`grep -c '^--- '`，子测试行带缩进不计）。两轮差 `2044 - 1991 = 53`，恰等于无 DSN 轮的 53 个 SKIP，且按包归属为 model 47、common 4、controller 2——model 侧 47 与阶段 0 记录的数字一致（阶段 0 的口径是 `common.CountTestSkip` 计数器，只覆盖 `skipWithoutDSN` 路径；common 的 4 例与 controller 的 2 例走裸 `t.Skip`，不计数）。

首轮只设两个 DSN 变量时仍剩 6 例跳过，逐项定位后补齐条件（这些是仓库测试自己的前置要求，不是迁移缺陷）：

- 4 例 PG 迁移锁用例读的是 `NEW_API_TEST_POSTGRES_DSN`（另一种拼写），其中 `TestMigrationLockMainAndLogDoNotBlockEachOther` 还要求 `NEW_API_TEST_POSTGRES_LOG_DSN` 指向**另一个库**。
- `TestRechargeInvalidatesQuotaCache` 需要真实 Redis（`NEW_API_REDIS_TEST_ADDR`）；`common` 的两个 key-lock 用例用 DB 15 并整库清、model 用 DB 14，必须给独立 Redis 实例。
- `TestTokenMigrationFromChar48ToVarchar128MySQL` 在目标库已存在 `tokens` 表时**主动拒绝运行**（保护外部库），所以 `TEST_MYSQL_DSN` 要指向空库 `newapi_ctrl`，不能复用被 model 迁移过的 `newapi_test`。

补验覆盖到的真实方言语义（53 例）：MySQL/PG 迁移 advisory lock 与 PG 锁超时导致启动失败、`OnConflict DoNothing` 在 MySQL 上的 `RowsAffected` 取值、`FOR UPDATE` 行锁（渠道服务端观测合并、状态更新多键累积禁用、订阅购买限额串行化、渠道按 tag 禁用回滚）、`DROP INDEX CONCURRENTLY` 与 gorm 执行器路由、日志索引 ensure/无效索引重建/列缺失跳过、`meta`/vendor/模型名在活行中的唯一索引、`quota_data` upsert 与唯一索引并发创建、PG 序列漂移同步、2FA/备份码/TOTP 并发与重放、真实 Redis 上 key lock 的跨连接互斥与 TTL 崩溃释放、充值/兑换后的用户额度缓存失效、Redis 缺哈希键重建、token 表 `char(48)→varchar(128)` 迁移在 MySQL/PG 上的兼容性。

边界：一次性单实例库（非多实例争抢的真实并发）；`-shuffle`/`-race` 仍由 CI 的独立 job 覆盖；三个临时容器、临时 env 文件与日志在收尾时删除。

