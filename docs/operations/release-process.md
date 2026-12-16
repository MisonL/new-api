# 版本管理与发布流程

本文件说明版本号、CHANGELOG 与 GitHub Release 的维护流程。它覆盖的是“出 tag 并产出发布产物”这条链路；把产物部署到正式环境仍按 [生产发布门禁](new-api-production-release-gates.md) 执行，并需要单独授权。

## 单一事实来源

- 根目录 `VERSION` 是唯一版本来源，内容带 `v` 前缀，例如 `v1.1.0`。
- 随包清单跟随 `VERSION` 同步，且不写 `v` 前缀：两个前端 `package.json`、`desktop/mygo-app/mygo.json`、`desktop/mygo-app/package.json`；迁移完成前 Tauri 的 `package.json`、`tauri.conf.json`、`Cargo.toml`（`[package] version`）与 `Cargo.lock` 里本包自身条目（`new-api-tauri-desktop`）仍在必选清单内。
- MyGo 桌面构建另有 `node scripts/check-version-sync.mjs`（`desktop/mygo-app/scripts/`）做二次校验，判据与 `version.mjs check` 相同；改同步规则时两处都要过测试。
- `CHANGELOG.md` 的最新已发布章节必须与 `VERSION` 一致；`Unreleased` 不允许带日期。
- Git tag 与 `VERSION` 完全一致（`v1.1.0`），使用 annotated tag，已发布的 tag 不移动、不删除。

## 工具

| 命令 | 作用 |
| --- | --- |
| `node scripts/version.mjs show` | 打印当前版本 |
| `node scripts/version.mjs check` | 校验所有清单与 `VERSION` 一致 |
| `node scripts/version.mjs sync` | 把所有清单对齐到 `VERSION` |
| `node scripts/version.mjs set v1.2.0` | 直接设定版本并同步清单 |
| `node scripts/version.mjs bump patch\|minor\|major` | 升版本并同步清单，打印后续步骤 |
| `node scripts/changelog.mjs check` | 校验章节顺序、日期、分组、条目格式与 `VERSION` 一致性 |
| `node scripts/changelog.mjs check --release 1.2.0` | 发布前预检：`Unreleased` 有内容、目标版本未存在、`VERSION` 等于目标 |
| `node scripts/changelog.mjs notes 1.2.0` | 输出该版本章节正文，用作 GitHub Release 说明 |
| `node scripts/changelog.mjs release 1.2.0 2026-12-14` | 把 `Unreleased` 归档为 `1.2.0`，落日期并更新页脚对比链接 |
| `make verify-versioning` | 同时跑版本检查与 CHANGELOG 检查 |

两个工具都是纯 Node 脚本，无第三方依赖。它们自己的回归测试是 `node --test scripts/version.test.mjs scripts/changelog.test.mjs`，CI 的 `version-changelog` job 每次都跑。

## 版本号规则

遵循 SemVer：

| 级别 | 触发条件 | 示例 |
| --- | --- | --- |
| MAJOR | 不兼容的 API、配置或数据变更 | 删除接口、改变计费口径 |
| MINOR | 向后兼容的新能力 | 新渠道接入、新设置项 |
| PATCH | 向后兼容的修复 | 缺陷修复、文案修正 |

预发布版本（如 `v1.2.0-beta.1`）不自动升位：`bump` 会拒绝带 prerelease 或 build 的当前版本，需要人工 `set`。稳定发布工作流只接受 `vMAJOR.MINOR.PATCH`。

## CHANGELOG 规则

- 结构：`# Changelog` 标题，`## [Unreleased]` 在前，其后按版本号严格递减的已发布章节，每节带 `YYYY-MM-DD`。
- 分组只允许 Keep a Changelog 的六类：`Added`、`Changed`、`Deprecated`、`Removed`、`Fixed`、`Security`；同一章节不重复分组。
- 条目必须是 `- ` 列表项，可以带缩进的子项；分组之间可以空行，不允许在分组外写内容。
- 已发布章节至少有一条记录；`Unreleased` 可以为空。
- 生成的正文会去掉页脚链接定义；页脚遵循 `[Unreleased]: <repo>/compare/vX.Y.Z...HEAD` 与 `[X.Y.Z]: <repo>/tree/vX.Y.Z` 形态时，`release` 自动补新版本的链接。

## 发布步骤

以 `v1.1.0` 之后发 `v1.2.0` 为例：

```bash
# 1. 把本版本改动写进 Unreleased 的对应分组
# 2. 升版本：VERSION 升到 v1.2.0，所有清单同步为 1.2.0
node scripts/version.mjs bump minor

# 3. 发布前预检：Unreleased 有内容、目标版本不存在、VERSION 已等于目标
node scripts/changelog.mjs check --release 1.2.0

# 4. 归档章节：Unreleased 内容变成 [1.2.0] - 日期，并新建空的 Unreleased
node scripts/changelog.mjs release 1.2.0 "$(date -u +%F)"

# 5. 终检
make verify-versioning
node --test scripts/version.test.mjs scripts/changelog.test.mjs

# 6. 提交并打 annotated tag
git add VERSION CHANGELOG.md web desktop
git commit -m "chore(release): v1.2.0"
git tag -a v1.2.0 -m v1.2.0

# 7. 推分支与 tag
git push origin dev
git push origin v1.2.0
```

然后在 Actions 手动触发以下工作流。桌面发布使用独立的 `desktop-v<version>` tag，避免网关 release 的“最新 release”指向非桌面版本；它由同一提交另打一个 annotated tag 并推送：

```bash
git tag -a desktop-v1.2.0 -m desktop-v1.2.0
git push origin desktop-v1.2.0
```

`desktop-v*` tag 推送会直接触发 `desktop-release.yml`，不依赖默认分支是否已注册该工作流；需要重跑时仍可手动 dispatch 并传入同一个 tag。

```bash
# --ref 必须指向待发布的 tag：workflow_dispatch 默认读取默认分支上的
# 工作流定义，默认分支落后时新门禁与 Release 说明生成不会生效。
gh workflow run release.yml --ref v1.2.0 -f tag=v1.2.0
gh workflow run docker-build.yml --ref v1.2.0 -f tag=v1.2.0
```

MyGo 更新签名依赖仓库 secret `MYGO_UPDATER_PRIVATE_KEY`；缺失时 `desktop-release.yml` 会在上传前失败，不允许退回无更新包发布。本地无密钥构建只产出应用并打印 `Not signing an update`，用于 PR 与联调。

| 工作流 | 产物 |
| --- | --- |
| `Release (Linux, macOS, Windows)` | 后端二进制与校验和 |
| `Release MyGo Desktop` | 桌面安装包、签名更新包与 `update-<target>.json` |
| `Docker Build` | 多架构镜像 |

三个工作流都会校验 tag 与 `VERSION` 一致，并在构建前跑 `changelog.mjs check`；Release 的正文由 `changelog.mjs notes` 生成（`body_path`）。任何一步失败就停下，不要带着半成品继续。

版本工具上线前打出的旧 tag（例如 `v1.1.0`）检出里没有这些脚本，不能再用新发布工作流重发；需要重出产物时从包含工具的提交发一个新的 PATCH 版本。

## 回滚

- 不撤回、不重打已发布的 tag：已拉取或缓存的客户端会看到版本号相同但内容不同的产物。
- 需要修正时发新的 PATCH 版本，并在 `CHANGELOG` 的 `Fixed` 中写清回滚原因。
- 正式环境回滚仍使用上一个镜像与 `deploy/compose/prod-env-exact.yml`，见生产发布门禁。