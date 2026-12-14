# Contributing

本仓库基于 [QuantumNous/new-api](https://github.com/QuantumNous/new-api) 独立维护，所有贡献以 AGPL-3.0 许可提交。

面向 agent 的完整工程规则在 [AGENTS.md](AGENTS.md)。本文件是给人看的入口：环境、验证、版本与提交。

## 环境

日常开发只使用完全隔离开发环境，不要直接连正式库或复用正式数据目录：

```bash
cp deploy/env/dev-isolated.env.example deploy/env/dev-isolated.env
docker compose -f deploy/compose/dev-isolated.yml --env-file deploy/env/dev-isolated.env up -d
```

前端默认在 `web/default` 下工作，包管理器统一用 `bun`。只读联调环境（可观察正式后端界面、但阻断一切写操作）见 [AGENTS.md](AGENTS.md) 第 7 节。

## 分支与提交

- 不在 `main` / `dev` 上直接提交功能改动；一个分支只做一件事。
- 分支名用 `feat/`、`fix/`、`docs/`、`refactor/`、`test/`、`chore/` 前缀。
- 提交信息用 Conventional Commits：`feat:`、`fix:`、`docs:`、`refactor:`、`test:`、`chore:`，正文写清为什么改、影响什么。
- 提交前看 `git status` 与 `git diff --cached`，只提交本任务的改动；不要提交 `.env`、日志目录、编辑器缓存或个人配置。
- 工作区可能有其他会话的未提交改动：不要用 `git reset --hard`、`git checkout --`、`git clean` 清理现场。

## 验证

按改动范围选择命令，提交 PR 前在本地跑过并保留输出：

```bash
# 后端
go test ./controller ./model ./relay/common ./relay/helper ./service

# web/default
cd web/default && bun run lint && bun run typecheck && bun run build

# web/classic
cd web/classic && bun run lint && bun test && bun run test:node && bun run build

# 门禁脚本自身
node --test scripts/version.test.mjs scripts/changelog.test.mjs
```

UI 改动要检查亮色/暗色主题、桌面端与移动端；classic 改动后必须用真实浏览器加载受影响路由并检查控制台错误。局部测试通过不代表全链路已验证，依赖真实数据库或真实渠道的结论要单独说明覆盖边界。

## 版本与 CHANGELOG

- `VERSION` 是唯一版本来源，所有随包清单必须与它一致；改版本用 `node scripts/version.mjs bump <patch|minor|major>`，不要手改单个清单。
- 功能改动写入 `CHANGELOG.md` 的 `Unreleased`，按 `Added`、`Changed`、`Deprecated`、`Removed`、`Fixed`、`Security` 分组，条目是 `- ` 列表项。
- 完整发布步骤（切章节、打 tag、触发发布工作流、回滚）见 [版本管理与发布流程](docs/operations/release-process.md)。
- 常用检查：`make verify-versioning`。

## PR

- 一个 PR 只做一件事，描述写清改动内容、验证方式、风险与回滚方式。
- 合并前必须通过 CI（`Repo Gates`），并且评审发现的 P0/P1/P2 问题已清零；P3 可以在描述中列明后保留。
- UI 改动附截图；涉及 API、数据库或配置变更的，写清兼容与迁移方式。
- 不要修改或重推别人正在评审的分支；不要通过 `--no-verify` 绕过 hook。

## 安全

- 密钥只从环境变量或密钥管理获取，不写进代码、示例配置、日志或提交信息。
- 发现安全漏洞不要开公开 issue，按 [SECURITY.md](.github/SECURITY.md) 的渠道报告。
- 日志中不记录密码、token、身份证号、手机号等敏感信息；需要排查时脱敏或只记 ID。

## 文档

- 中文单入口，术语统一，代码、注释与 Markdown 不使用 Emoji 或装饰性符号。
- 行为变化同步更新 README、运维文档与 CHANGELOG；文档引用必须指向真实存在的文件与截图。
- 验证证据写入 `docs/reviews/CR-<主题>-<日期>.md`，设计意图写入 `docs/architecture/`，入口见 [文档索引](docs/README.md)。