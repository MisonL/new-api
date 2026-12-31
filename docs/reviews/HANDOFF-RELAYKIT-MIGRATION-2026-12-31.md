# 交接：relaykit 迁移分支与全维度循环评审（截至 2026-12-31）

读者：主 Agent（orca session `4a3db501-f699-4e41-bf19-befe58c0e866`）。
目的：把本分支的开发、验证、评审台账、环境配方和**当前已失效的合并就绪结论**完整交清，
使接手方不必回放聊天记录即可继续推进。

## 1. 一句话现状与三条硬警告

relaykit 迁移（阶段 0–6）与本地增强的开发已完成，并在 2026-12-20 通过第 1–8 轮循环评审把
P0–P3 清零（HEAD `6d5719210`）。但：

1. **合并就绪结论已失效**。2026-12-31 实测：`origin/dev` 已领先本分支 **91 个提交**
   （12-20 采样时是 4 个），`git merge-tree --write-tree origin/dev HEAD` 现在**退出码 1**，
   出现 9 个文本冲突文件，其中包含 `service/convert.go`（迁移的核心 facade）与
   `relay/channel/claude/relay-claude.go`。原先「文本干净、只需改 6 个文件的 import」的判定
   不再成立。
2. **宿主 types/dto 的语义冲突面扩大**。自 merge-base `241cfa377` 起，dev 侧改动过的 Go 文件里
   有 **38 个** import `new-api/types` 或 `new-api/dto`（当时登记的是 6 个）。合并后必须逐文件核
   符号是否仍在宿主包，再按既有口径改指 `relaykit/types`、`relaykit/dto`。
3. **未 push、无 PR、CI 从未在本分支跑过**。所有绿色结论都是本机验证，仓库门禁
   （`.github/workflows/repo-gates.yml`）尚未执行过一次；`origin/dev` 不含 `relaykit/`。
4. **分支只存在于这块卷上**（未 push 即无第二份）。已建离线备份
   命名规则 `~/new-api-evidence/relaykit-migration-branch-<tip短号>.bundle`（`git bundle verify` 退出码 0，含
   `241cfa377..tip` 的分支提交；交接当日的最新一份见 §12 查阅指引末行）。恢复：`git fetch <bundle 路径> refs/heads/feat/relaykit-migration:refs/heads/feat/relaykit-migration`。
   分支再有新提交时请重做 bundle 覆盖式备份（换新文件名，别覆盖旧的对账锚点）。

## 2. 坐标

| 项 | 值 |
| --- | --- |
| worktree | `/Volumes/GLOWAY/code/new-api/relaykit-migration` |
| 分支 | `feat/relaykit-migration`（未 push） |
| HEAD | `a4ce670d7`（本文档提交）；最后一个开发/评审提交为 `6d5719210`（2026-12-20 19:26），其后仅追加本交接文档 |
| 起点 | dev `7f5a49e17`；merge-base(origin/dev, HEAD) = `241cfa377` |
| 领先/落后 | 2026-12-31 在 `6d5719210` 上实测 `git rev-list --left-right --count origin/dev...HEAD` = `91 88`；此后仅追加交接文档提交，合并前以实测为准 |
| 离线备份 | `~/new-api-evidence/relaykit-migration-branch-<tip短号>.bundle`（每次交接/收口后重新打包，验 `git bundle verify`） |
| 上游钉点 | `relaykit/VERSION` = v1.3.0，pin `789c97019`；本地分叉台账 `relaykit/LOCAL_PATCHES.md` |
| 评审记录 | `docs/reviews/CR-RELAYKIT-FULL-REVIEW-2026-12-19.md`（§1–§16）、`docs/reviews/CR-RELAYKIT-MERGE-READINESS-2026-12-19.md` |
| 阶段 0–6 各自做了什么、真实渠道验收 | `docs/reviews/CR-RELAYKIT-STAGE*.md`（阶段 0–3 文件名日期为 2026-12-17，阶段 4 分为 `STAGE4-BATCH2`/`BATCH3`、阶段 5/6 为 2026-12-18，验收见 `CR-RELAYKIT-STAGE6-REALCHANNEL-2026-12-19.md`） |
| 实施依据 | `docs/superpowers/specs/2026-09-30-relaykit-migration-design.md`（§7.1 为 2026-12-17 后口径，优先于早期正文） |

## 3. 本分支的开发内容（净改动面）

- **relaykit 独立 module**：协议转换、dto、types、常量从宿主迁入；宿主 `service/convert.go` 收成
  43 行纯 facade；通道级 11 个转换器 = 4 个一行 facade + 7 个真删名。
- **本地增强全部保留并接入两前端**：`global.effort_tail_model_ids`（真实模型 ID 不裁等级尾缀）、
  `global.thinking_model_blacklist`（含 `re:` 正则条目）、渠道级 `max_prompt_tokens`、
  Header Profile 三档透传与 `pass_headers`、请求日志透传模式与来源标记迁移。
  设置页落点：`web/default/src/features/system-settings/models/global-settings-card.tsx`、
  `web/classic/src/pages/Setting/Model/SettingGlobalModel.jsx`（两处都有 `re:` 语法提示文案）。
- **评审期加固**（第 1–8 轮）：黑名单/尾缀解析口径统一、Gemini/Claude 非委托通道接线、
  SSE 索引与严格校验、复制渠道校验一致性、请求体上限与三库兼容、缓存与正则编译成本。

## 4. 提交链（按归属轮次）

第 1–3 轮（2026-12-19/20 上半天）逐条清单见 CR §9、§12.3、§12.8；关键提交：
`3ade99c19`、`d3078b5d1`、`fd9007f14`、`4c8c34a3e`、`662004f81`、`3f62439f2`、`8590104f8`（第 1 轮处置）；
第 2 轮复评落地 2 处改动（CR §11）；`af4bccd5a`（两前端全局模型设置页字段 + 语言文件）；
`13a20c3c7`、`4afd2c08e`、`668605d65`、`ef022945c`（第 3 轮 R3 系列修复：尾缀解析接黑名单、
DeepSeek/xAI 同口径、复制渠道 other_settings/param_override、正则编译缓存）。

第 4 轮处置（基线 `2f9a28e29`）：

| 提交 | 内容 |
| --- | --- |
| `d2c4d93bb` | controller：抽出 `validateChannelContent`，复制渠道整条复用保存路径校验（F-1，9 类脏行用例） |
| `dd5dce83d` | setting/reasoning：`ParseLegacyModelSuffix` 改走宿主黑名单入口（F-3；后被第 5 轮判定引入新分叉） |
| `af8b1fe2c` | gemini：`ThinkingAdaptor` 与 `GetRequestURL` 遵守黑名单（F-2） |
| `12cda51e1` | openai/vertex/volcengine：后缀裁剪同时查 `UpstreamModelName`（同族收口，3 个测试函数） |
| `8ef97c18c` | docs：CR §13 + F-4/F-5 订正 |
| `0793b3fef`、`b09e4e5a5` | docs：合并采样、测试环境构建与运行时证据（§13.6） |

第 5 轮处置（基线 `0793b3fef`）：`6837e90f3`（黑名单两形式匹配，P2 修复）、
`052691b27`（CR §14 + §13 口径订正）、`4988a95bc`（§14.6 环境复验）。

第 6–8 轮处置（基线 `b09e4e5a5`）：`605214fd8`（空裸名不参与正则、删死代码 `trimModelThinking`、
补 handler 级用例与对照）、`60a4ef0e6`（CR §15）、`c936a0fe6`（§15.5 与文字订正）、
`1ffd22def`（§15.6/§15.7 + 合并采样）、`6d5719210`（§16 环境复验与真实链路 A/B）。

## 5. 评审台账（轮次、范围、评审者、结果）

| 轮 | 范围/基线提交号 | 评审方式 | 新增（P0/P1/P2/P3） | 处置 |
| --- | --- | --- | --- | --- |
| 1 | 本分支相对 dev 净改动 | 6 路 + 2 深度通道（独立 subagent） | 0 / 4 / 16 / 14 | P1 全修；P2 修 11、裁定 4、阻塞 1；P3 修 7、遗留 6（CR §3–§9） |
| 2 | 同净改动，定向猎取可达 P0/P1 | G1/G2/G3 三路独立复核 | 0 / 0 / 复核后 4 / 2 | 落地 2 处改动，其余裁定保留并登记（CR §11） |
| 3 | 补前端面、CI 面、测试环境证据 | 独立复评（新上下文） | 0 / 0 / 5 / 3 | R3-1~R3-8 全部已修（CR §12.2、§12.8） |
| 4 | `2f9a28e29..12cda51e1`（18 提交） | 另一名独立评审者；两次 API 中断后续跑 | 0 / 0 / 2 / 3 + 3 观察 | F-1~F-5 全修，见第 4 轮提交链（CR §13） |
| 5 | `2f9a28e29..0793b3fef`（20 提交） | 新上下文独立评审者 | 0 / 0 / 1 / 6 + 2 观察 | R5-1 修复 `6837e90f3`；P3 处置见 CR §14.3 |
| 6 | `b09e4e5a5..4988a95bc`（3 提交） | 新上下文独立评审者 | 0 / 0 / 0 / 8 + 观察 | R6-P3 全部处置（CR §15.2） |
| 7 | `4988a95bc..60a4ef0e6`（2 提交） | 第 6 轮评审者续跑复评 | 0 / 0 / 0 / 4（皆文字类） | 全部订正（CR §15.5） |
| 8 | `60a4ef0e6..c936a0fe6`（1 提交） | 同上，只核文字 | 0 | 四条 R7-P3 核实落地，无新增（CR §15.6） |

结论：截至 `6d5719210`，P0–P3 清零且有复评记录。**该结论只覆盖到该提交号，不覆盖
「与今天的 dev 合并后的树」**。

## 6. 关键不变量（改这些会出事）

- **黑名单/尾缀两形式匹配**：`model_setting.ShouldPreserveThinkingSuffix` 与
  `ShouldPreserveEffortTail` 同口径，精确与 `re:` 条目都匹配「请求完整名 + 去命名空间裸名」；
  方向是单向覆盖——裸名条目覆盖带命名空间的请求，带命名空间的条目不覆盖裸名请求。
  尾随斜杠产生的空裸名不参与正则判定。全部后缀解析/裁剪落点（9 个宿主文件、17 处调用）经
  同一谓词，不要再在各落点各查一种名字形式。
- **默认黑名单的两条条目**（`moonshotai/kimi-k2-thinking`、`kimi-k2-thinking`）现在对任意
  命名空间的同名模型生效，属默认配置的可观察变化，发布说明必须写；不想扩散只能只登记带命名
  空间的条目（锚定正则挡不住派生裸名）。
- **复制渠道 = 保存路径同一套判定**：`validateChannelContent(&clone, false)`，不写回归一化结果；
  11 类脏行用例钉住。改校验时序或改用 `validateChannel` 会破坏「逐字段一致」。
- **facade 与适配器职责**：逻辑下沉进适配器后，未委托该适配器的通道会静默丢逻辑（阶段 6 的
  两类 P1 就是这里）；新增通道或改委托矩阵时必须重新过一遍审计。
- **`relaykit/dto` 不能与宿主 dto 做别名**：136 个同名类型里 33 个字段两边不同（基线实测），
  上游也是改 import 而非别名；`ProcessTools` 的「未知工具类型不再静默丢弃」是本地分叉，
  台账见 `relaykit/LOCAL_PATCHES.md` 的 dto 章节。
- **流式与 SSE 索引**：宿主侧做流过滤会破坏 SSE 索引，相关严格校验（Claude 错误帧、
  finish_reason 归一）留在 kit 侧或成对处理，见 CR §12.6/§12.7。

## 7. 验证口径与可复跑命令

```bash
# 双 module 一律 GOWORK=off；-C relaykit 的 -C 必须是第一个参数
cd /Volumes/GLOWAY/code/new-api/relaykit-migration
GOWORK=off go build ./...
GOWORK=off go vet ./...
GOWORK=off go test ./... -count=1                 # 2026-12-20 基线：72 包 ok，0 FAIL
GOWORK=off go test -race -count=1 -timeout 20m ./service ./model ./relay ./relay/common ./relay/helper
GOWORK=off go test -C relaykit ./... -count=1     # 12 包 ok
GOWORK=off go test -race -count=1 -timeout 20m -C relaykit ./...
# 5 个 relaykit 门禁（全部 exit 0 才算完）
python3 scripts/relaykit-citation-check.py --ref 789c97019
python3 scripts/relaykit-doc-structure-check.py
python3 scripts/relaykit-c-symbols-check.py
bash scripts/relaykit-dto-compat.sh --strict
python3 scripts/relaykit-gate-selfcheck.py        # 约 3 分钟，勿与别的重活并发
# 前端（改动涉及 web 时必须跑）
cd web/default && bun run lint && bun run typecheck && bun run format:check && bun run test && bun run build
cd web/classic && bun run lint && bun test && bun run test:node && bun run build && bun run i18n:coverage && bun run i18n:complete
```

纪律（本项目硬要求）：验证命令先写日志再单独取 `$?`，不要靠 `| tail`/`| grep` 的退出码判断成败；
`-overlay` 的 JSON 必须带 `{"Replace": {绝对路径: /tmp 副本}}` 包装，否则静默不生效。

## 8. 测试环境复建配方（评审栈，与 3001/13000 隔离）

1. 运行时目录与环境文件（`chmod 600`，随机密钥）：

```bash
umask 077; RT=/Volumes/GLOWAY/code/new-api/relaykit-migration/.dev-docker/runtime/relaykit-review
mkdir -p "$RT/data" "$RT/logs" "$RT/postgres"
PG_PW=$(openssl rand -hex 16); RD_PW=$(openssl rand -hex 16)
cat > /tmp/relaykit-review.env <<EOF
DEV_NEW_API_IMAGE=new-api-local:relaykit-review
DEV_COMPOSE_PROJECT_NAME=relaykit-review
DEV_NEW_API_PORT=3003
DEV_POSTGRES_PORT=5435
DEV_REDIS_PORT=6382
DEV_NEW_API_DATA_DIR=$RT/data
DEV_NEW_API_LOG_DIR=$RT/logs
DEV_POSTGRES_DATA_DIR=$RT/postgres
DEV_SESSION_SECRET=$(openssl rand -hex 32)
DEV_CRYPTO_SECRET=$(openssl rand -hex 32)
DEV_POSTGRES_USER=root
DEV_POSTGRES_PASSWORD=$PG_PW
DEV_POSTGRES_DB=new-api-relaykit-review
DEV_SQL_DSN=postgres://root:$PG_PW@postgres:5432/new-api-relaykit-review?sslmode=disable
DEV_REDIS_PASSWORD=$RD_PW
DEV_REDIS_CONN_STRING=redis://:$RD_PW@redis:6379
DEV_NODE_NAME=relaykit-review-node-1
DEV_CHANNEL_CACHE_SYNC_ENABLED=false
DEV_CHANNEL_ROUTING_V2_ENABLED=true
EOF
chmod 600 /tmp/relaykit-review.env
```

2. 构建与起栈（构建容器不继承宿主代理，必须显式传）：

```bash
cd /Volumes/GLOWAY/code/new-api/relaykit-migration
HTTPS_PROXY=http://host.docker.internal:7890 HTTP_PROXY=http://host.docker.internal:7890 \
NO_PROXY=host.docker.internal,127.0.0.1 scripts/build-docker-local.sh new-api-local:relaykit-review
docker compose -f deploy/compose/dev-isolated.yml --env-file /tmp/relaykit-review.env up -d
```

3. 身份核对（`healthy` 不等于跑最新代码）：

```bash
docker exec relaykit-review-new-api-1 /new-api --build-info   # commit 必须等于 git rev-parse HEAD
curl -fsS http://127.0.0.1:3003/api/status
```

4. 铺设与探针（`/api/setup` 建 root → 登录取 cookie → 建渠道 → 建 token → 烟测 → 脏行复制
   → 401/503 → 黑名单 A/B）；受 `UserAuth()` 保护的后台接口必须同时带 cookie 和
   `New-Api-User: <用户ID>`，否则 401。
5. 拆除：`docker compose ... down`、删运行时目录、`docker rmi new-api-local:relaykit-review`、
   删 `/tmp/relaykit-review.*` 与令牌文件。

已踩过的坑（都记进 CR）：
- `DEV_SQL_DSN` 用 libpq 的 `host=... dbname=...` 形式会被 `model.chooseDB` 当 MySQL DSN，
  启动即 `invalid DSN: missing the slash separating the database name` 并重启循环——必须写
  `postgres://` URL。
- `DEV_CHANNEL_ROUTING_V2_ENABLED=true` 时渠道 PUT 带 `priority` 或 `weight` 会被拒
  （「已迁移到 route scope」），拿 GET 回来的对象直接 PUT 前要先删这两个字段。
- 上游可用性：本机 magpie（`127.0.0.1:3425`）的 chat 通道在 12-20 一度插件宿主故障（
  `/v1/models` 正常、chat 无字节），同日稍后自行恢复并拿到真实 200。复验前先探一次。

## 9. 2026-12-31 的现实核对（接手前必读）

```
git rev-list --left-right --count origin/dev...HEAD      # 2026-12-31 在 6d5719210 上为 91 88
git merge-base origin/dev HEAD                           # 241cfa37729141cf4e95aa377afa13c709b5d34d
git merge-tree --write-tree origin/dev HEAD              # exit 1（12-20 时是 exit 0）
git cat-file -e origin/dev:relaykit/go.mod               # 不存在：迁移未进 dev
git ls-remote origin refs/heads/feat/relaykit-migration  # 无输出：分支未 push
```

merge-tree 的 9 个冲突路径：

```
controller/channel.go
controller/channel_header_profile_test.go
controller/channel_header_profile_validation.go
controller/relay_terminal_error_test.go
docs/reviews/README.md
relay/channel/claude/relay-claude.go
relay/channel/claude/relay_claude_test.go
service/channel_affinity.go
service/convert.go
```

含义：dev 这 9 天推进的方向（Codex 头透传三档、渠道校验、终态错误、Claude 边车与搜索补评回合）
正落在本分支改过的同一批文件上，`service/convert.go` 这个「43 行纯 facade」是冲突方之一——
追平 dev 不是机械改 import，需要人工判断双方语义并重新验证。另有 38 个 dev 改动文件 import
宿主 types/dto，合并后要逐个核符号归属（部分符号仍留在宿主，如 `types.PriceData`、
`types.Set`、`types.RWMap`、`types.SyntheticCompactStateScope`、`GroupRatioInfo`）。

## 10. 建议的下一步（顺序）

1. 在**独立 worktree**（不要动本 worktree，也不要用 `--force` 类参数）把 dev 追平：
   `git fetch origin dev` → 从本分支建临时分支 → `git merge origin/dev` → 逐文件解 9 处冲突 →
   按 §三 的口径把失效 import 改指 relaykit → `gofmt`。
2. 对合并后的树跑 §7 全部命令 + §8 环境复验（`--build-info` commit 必须等于合并提交号）。
3. 三库语义用例按 `CR-RELAYKIT-MERGE-READINESS` §六 的方法补验（真实 MySQL/PG/Redis）。
4. 更新 `CR-RELAYKIT-MERGE-READINESS-2026-12-19.md` 的采样段（写明新采样点与冲突处置），
   并按 AGENTS 第 13 节对「合并解冲突结果」再走一轮独立复评——这不是走过场，12-20 那轮
   F-1/F-2 就是复评时才发现的真问题。
5. 交用户拍板后 push + 开 PR，让 CI 跑；CI 绿再谈合并与发布。

需要用户决定的点：

- 阶段 7（上游重钉 `6e40d9a63`）是否列入下一项：设计稿 §7.1 明确「不在本实施方案内」。
- 默认黑名单跨命名空间生效这条行为变化，是接受（写发布说明）还是改成只登记带命名空间条目。
- dev 已领先的 91 个提交里与本分支重叠的部分，是否要求上游先合某些 PR 以减少冲突面。

## 11. 已知边界与未覆盖

- 官方 `api.anthropic.com` / Gemini API 端点的 200 验收未取得（已验的是第三方方言端点与
  magpie 映射模型 `qoder/efficient`）；Responses 入站打 type 14/24 由宿主能力闸门 503。
- R5-1 的真实上游改写行为已在 magpie 上做过 A/B（完整名 vs 裁剪名，见 CR §16），
  官方端点上仍未验。
- 前端门禁最后一次全量执行在第 3 轮（12-20 第 4 轮后端面无改动，第 5–8 轮只跑 Go 面）。
- 历史 merge-tree 哈希（`146d93db9…`、`8e91aceaf…`、`098349732…`、`4f1efe141…`）都是各自
  采样时刻 `origin/dev` 位置上的值，不可复用（文档已注明）。

## 12. 查阅指引（按需要查的东西）

| 想查 | 去哪 |
| --- | --- |
| 每轮发现了什么、怎么处置、跑了什么命令、退出码 | `docs/reviews/CR-RELAYKIT-FULL-REVIEW-2026-12-19.md` §3–§16 |
| 合并就绪与三库补验、临时 worktree 的清理方法 | `docs/reviews/CR-RELAYKIT-MERGE-READINESS-2026-12-19.md` §二–§六 |
| 阶段 0–6 各自做了什么、真实渠道验收 | `docs/reviews/CR-RELAYKIT-STAGE*.md`（0–3 为 12-17，4 为 `STAGE4-BATCH2`/`BATCH3`、5/6 为 12-18）、`CR-RELAYKIT-STAGE6-REALCHANNEL-2026-12-19.md` |
| 设计口径、终态、D1/D2/D3 裁定、阶段 7 边界 | `docs/superpowers/specs/2026-09-30-relaykit-migration-design.md`（§7.1、§11 轮次表） |
| 本地分叉逐条（含 dto） | `relaykit/LOCAL_PATCHES.md` |
| 某轮修复的具体判断依据 | 直接 `git show <提交号>`，提交信息里写了为什么与影响 |
| 评审者报告原文 | 不在仓库里（各轮只落摘要 + 可复算证据）；复现按 §7 的命令与反向变异方法 |
| 分支离线备份 | `ls -1 ~/new-api-evidence/relaykit-migration-branch-*.bundle`（文件名即打包时的分支 tip；每次交接或收口后重新打包一份，并在 `~/new-api-evidence/relaykit-handoff-pointer.md` 里记下最新文件名） |
