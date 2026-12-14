# new-api 交接记录（2026-12-14）

本文件记录当前仓库状态、本阶段完成的工作、发布操作注意事项与待决策事项。更早的历史请从 [文档索引](README.md) 与 `docs/reviews/` 进入；本文件只保证记录 2026-12-14 的现场。

## 2026-12-15 更新

- `v1.2.1` 已发布：补齐 macOS Intel 与 Windows ARM64 后端产物，Release 共 17 个资产，GHCR 多架构镜像同步。
- `dev` 已通过 PR #9 合回 `main`（`01d390321`）；默认分支具备版本/CHANGELOG 门禁。
- 隔离开发环境已按 `v1.2.1` 重建并完成全维度评审；正式环境已从 `v1.1.0` 升级到 `v1.2.1`，镜像按 digest 固定为 `ghcr.io/misonl/new-api:v1.2.1@sha256:3bc46d1b...`。
- 生产升级前已做 373MB 逻辑备份并完成隔离库抽样恢复；上一镜像与 `.env` 快照保留，可回滚。
- 桌面端 MyGo 迁移已落地 `desktop/mygo-app` 的阶段 A（Task 1-5）与阶段 B 的 Task 6-9；Task 10-16、三平台 GUI 验证矩阵与更新密钥仍未完成，`desktop/tauri-app` 保持不动。
- 详细证据见 [CR-RELEASE-REVIEW-2026-12-15](reviews/CR-RELEASE-REVIEW-2026-12-15.md)。

## 当前状态

| 项目 | 状态 |
| --- | --- |
| 分支 | `dev`，HEAD `3370097f4`，与 `origin/dev` 一致 |
| 版本 | `VERSION` = `v1.2.0`，所有随包清单一致 |
| Tag | annotated tag `v1.2.0`，指向 `5cc9db608` |
| GitHub Release | https://github.com/MisonL/new-api/releases/tag/v1.2.0，已发布（非草稿、非预发布），15 个资产 |
| 后端二进制 | linux amd64/arm64、macOS arm64、Windows amd64，各平台带 checksums |
| 桌面安装包 | dmg、app.tar.gz、AppImage、deb、rpm、setup.exe、msi，统一 checksums |
| Docker 镜像 | 多架构（amd64/arm64）已推送 GHCR |
| 生产环境 | **未部署 v1.2.0**；生产升级需按门禁流程单独授权 |
| CI | `Repo Gates` 对 `3370097f4` 通过（含新增的 version-changelog job） |

## 本阶段完成的工作

提交序列（`b6c485d25..HEAD`）：

| 提交 | 内容 |
| --- | --- |
| `d720dcddf` | 版本单一源与 CHANGELOG 工具 + 回归测试（31 个用例），前端清单从 1.0.0 对齐到 VERSION |
| `34cb6d41f` | CI 接入版本/CHANGELOG 门禁；三条发布工作流在 tag 解析后校验结构并生成 Release 说明 |
| `e0363347d` | 发布流程、贡献指南、editorconfig、dependabot、README/makefile/AGENTS 更新 |
| `97923978f` | 桌面端 MyGo 迁移实施方案（spike 结论、架构、16 任务、验收矩阵、五项锁定决策） |
| `3ac0c76b9` | 按 v1.1.0 以来的提交补全 1.2.0 变更记录 |
| `5cc9db608` | chore(release): v1.2.0，VERSION/清单/Cargo.lock 同步，CHANGELOG 归档并打 tag |
| `34dbd0774` | 文档修正：`workflow_dispatch` 必须 `--ref v<tag>` |
| `3370097f4` | README 上游功能差异改为列表汇总 |

桌面端选型结论：MyGo（v1.0.0-beta.13）替代 Tauri 2，基于 4 个只读 subagent、2 轮 Codex 评审与可运行 spike（外部 localhost 页面、preload、自定义协议、sidecar、单实例、托盘、退出时序均已验证）。实施未开始。

前置工作（本阶段之前、同属 1.2.0 范围）：README 按当前功能重写并在开头完整列出相对上游的差异（`19fada4b6`）、Docker 日志噪声定位与生产版本对齐、桌面端技术选型调研。更早的审计与修复记录以 `docs/reviews/` 和 `AGENTS.md` 第 9 节的索引为准。

## 关键文件

- `VERSION`、`CHANGELOG.md`：版本与变更记录的唯一来源
- `scripts/version.mjs`、`scripts/changelog.mjs`：检查/同步/切章节/生成 Release 说明，均带 `*.test.mjs`
- `docs/operations/release-process.md`：完整发版步骤与回滚口径
- `docs/operations/new-api-production-release-gates.md`：生产部署门禁
- `docs/architecture/desktop-mygo-migration-plan.md`：桌面迁移方案
- `CONTRIBUTING.md`、`.editorconfig`、`.github/dependabot.yml`：协作与依赖更新规范
- `AGENTS.md`：仓库执行规则（提交前 `make verify-versioning`）

## 发布注意事项

1. `workflow_dispatch` 默认读取默认分支上的工作流定义。`main` 落后于 `dev` 时，必须用 `--ref v<tag>` 触发，否则 tag 内的版本/CHANGELOG 门禁与 Release 说明生成不会生效（v1.2.0 首次发布踩过，正文已手工补齐）。
2. 本工具上线前的旧 tag（`v1.1.0` 及更早）检出里没有版本脚本，不能再用新发布工作流重发；需要重出产物时发新的 PATCH 版本。
3. 已发布的 tag 不移动、不删除；修正走新 PATCH 版本并在 `Fixed` 中说明。
4. 生产部署与发 tag 分开：镜像、二进制发布完成不代表生产已升级。

## 待决策与未完成

- **`dev` 是否合回 `main`**：未做。合并前需确认分支保护与发布分支策略；不合并时发布必须带 `--ref`。
- **生产升级到 v1.2.0**：未做，需单独授权，按 `new-api-production-release-gates.md` 执行并保留回滚镜像。
- **MyGo 迁移实施**：未开始，按方案文档的阶段 A-E 与 16 个任务推进；首版需生成 Ed25519 更新密钥并配置 `MYGO_UPDATER_PRIVATE_KEY`。
- **二进制覆盖缺口**：无 macOS Intel、Windows ARM64、32 位产物；需要时调整发布矩阵或本地交叉编译。
- **后续版本**：`Unreleased` 当前为空，下一批改动直接写入；发版按 `release-process.md` 走。

## 验证证据（2026-12-14）

- `node --test scripts/version.test.mjs scripts/changelog.test.mjs`：31 个用例全部通过。
- `make verify-versioning`：VERSION 与全部清单一致，CHANGELOG 结构有效。
- `Repo Gates`：`5cc9db608`、`34dbd0774`、`3370097f4` 均 success。
- 三条发布工作流：`Release (Linux, macOS, Windows)`、`Release Tauri Desktop`、Docker 构建均 success。
- Release API：`body_len=3915`，`assets=15`，`isDraft=false`。
