# CR: relaykit 迁移阶段 0（unshallow 与 CI 门禁基线）

采样时间：2026-12-17
执行位置：独立 worktree `/Volumes/GLOWAY/code/new-api/relaykit-migration`，分支 `feat/relaykit-migration`
起点提交：`7f5a49e17`
依据：`docs/superpowers/specs/2026-09-30-relaykit-migration-design.md` 阶段 0（实施口径以 §7.1 为准）

## 结论

阶段 0 的 3 项动作已完成或确认已满足：

1. upstream 历史已 unshallow，`merge-base` 恢复可用（`dac55f0f`，与设计文档记录一致）。
2. CI 门禁已存在并满足方案要求：`pull_request` 触发、两个 module 加嵌套模块、`-count=1`、固定 seed shuffle，`TestGolden` 由 `service` 包全量测试覆盖。
3. `relay/common/responses_tool_names.go` 与两个测试文件均已纳入版本控制。

本记录同时纠正设计文档第 9 节两处过时描述（CI 门禁与 `make test`），见「方案描述与现状的差异」。

## 命令与结果

### 1. unshallow

```
git fetch --unshallow upstream
```

退出码 0。`git rev-parse --is-shallow-repository` 由 `true` 变为 `false`；`git rev-list --count HEAD` = 7860，`upstream/main` = 6786；`git merge-base HEAD upstream/main` = `dac55f0fdeb16bbbc2bdc472bda14e60431f3845`，与设计文档「阶段 0 的 unshallow」段记录的真实共同祖先一致。unshallow 前 `.git/shallow` 的边界为 `9724ef1b2` 与 `c6741c36a`。

采样时 `upstream/main` 由 `6e40d9a63`（2026-12-05）前进到 `65e80c796`。本迁移仍按 §7.1 D1 以钉点 `789c97019` 引入 relaykit；上游跟进列为阶段 7，不在本次实施范围。

### 2. CI 门禁

现仓库 `.github/workflows/repo-gates.yml`（2026-12-14 起接入，`34cb6d41f` 与 `980e08a07` 等提交演进）已覆盖方案要求：

- 触发：`pull_request`（`opened`/`reopened`/`synchronize`）与 `push`（`main`/`dev`）。
- `go-tests`：`go build ./...`、`go vet ./...`、`./scripts/go-test-all.sh -count=1`、`govulncheck@v1.9.0`。
- `shuffle-tests`：`./scripts/go-test-all.sh -count=1 -shuffle=1`（固定 seed，失败可复现）。
- `race-tests`：`go test -race -count=1 -timeout 20m ./service ./model ./relay ./relay/common ./relay/helper`。
- `frontend-checks`：两个前端的 audit/format/lint/typecheck/单测。

`scripts/go-test-all.sh` 以 `go.mod` 枚举全部模块，当前包含根模块、`tools/relaykit-dto-compat`、`desktop/mygo-app`；阶段 1 引入 `relaykit/` 后它会作为嵌套模块自动进入同一脚本，无需另加门禁。`TestGolden` 是 `service` 包测试，已由根模块全量测试覆盖；阶段 6 之后由 `relaykit/relayconvert` 的 `go test ./...` 覆盖。

### 3. 未跟踪文件

```
git ls-files relay/common/responses_tool_names.go \
  relay/common/responses_tool_names_test.go \
  relay/common/responses_tool_names_restore_test.go
```

三个路径均返回，`git status --short relay/common/` 为空。阶段 0 的「纳入版本控制」判据已满足。

### 4. 本机基线

本机 Go：`go version go1.27.5 darwin/amd64`，`go.mod` 为 `go 1.27.5`，与 CI 钉的 `1.27.5` 一致。`web/default/dist` 与 `web/classic/dist` 不存在（被 gitignore，`go build ./...` 的 embed 检查需要），按 CI 同款方式放占位 `index.html` 后执行：

```
go build ./...
go vet ./...
go test -count=1 ./controller ./model ./relay/common ./relay/helper ./service
```

整体退出码 0。分项：`controller` 20.165s、`model` 15.955s、`relay/common` 0.109s、`relay/helper` 23.912s、`service` 21.879s，五个包全部 `ok`。

全量脚本：

```
./scripts/go-test-all.sh -count=1
```

退出码 0。共 89 个 Go 包：71 个 `ok`，无 `FAIL`，其余为 `no test files`。嵌套模块 `tools/relaykit-dto-compat` `ok` 0.054s、`desktop/mygo-app/internal/desktop` `ok` 1.884s。脚本结尾报告 `skipped 47 test cases`（`NEW_API_TEST_MYSQL_DSN` / `NEW_API_TEST_POSTGRES_DSN` 未设置）。

### 5. 方案描述与现状的差异

设计文档第 9 节写「本仓库当前 7 个 workflow 中没有一个跑 `go test`」「`make test` 目标本仓库不存在，须照抄上游」。现状是 `repo-gates.yml` 已存在并跑全量测试，且用仓库自有的 `scripts/go-test-all.sh` 替代了上游 `make test`。阶段 0 的处理：

- 不新增 `makefile` 的 `test` 目标：它与 `go-test-all.sh` 会形成两套门禁，且 CI 已不依赖 `make test`。阶段 0 的判据「CI 能在 `pull_request` 上跑通现有测试」按现状满足。
- 第 9 节的这两句作为设计期记录保留，不追改；以本记录为阶段 0 的现状依据。

## 边界与未覆盖

- 本机未跑 `-shuffle` 与 `-race` 全量：CI 有独立 `shuffle-tests` 与 `race-tests` job；本机只跑默认顺序与 `-count=1`。CI 的实际执行需推送分支后确认。
- 47 个三库语义用例因未配置 MySQL/PostgreSQL DSN 而跳过；本轮未覆盖真实数据库差异。（2026-12-19 已补验：在一次性 MySQL 8.4 / PostgreSQL 15 / Redis 7 上 `common`+`model`+`controller` 53 例门控用例全部执行通过、SKIP 0，见 `CR-RELAYKIT-MERGE-READINESS-2026-12-19.md` §六。）
- `web/*/dist/index.html` 占位文件仅为本机 `go build` 准备，被 gitignore，不提交。
- 未推送、未创建 PR。