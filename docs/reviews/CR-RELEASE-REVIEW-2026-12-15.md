# 发布评审：v1.2.1 与正式环境升级（2026-12-15）

## 范围

- 发布矩阵补齐 macOS Intel（darwin/amd64）与 Windows ARM64 后端产物，发版 `v1.2.1`。
- `dev` 合回 `main`（PR #9）。
- 隔离开发环境升级到 `v1.2.1` 并做全维度评审。
- 正式环境从 `v1.1.0`（提交 `b6c485d25`）升级到 `v1.2.1`（提交 `bce3ba8f5`）。

## 发布与代码状态

| 项目 | 值 |
| --- | --- |
| `VERSION` | `v1.2.1` |
| tag `v1.2.1` | `bce3ba8f51f687f07dedd10f73e07ccec04e3536` |
| `main` | `01d390321`（PR #9 合并提交） |
| Release 资产 | 17 个：6 个后端二进制、3 个校验和、8 个桌面安装包 |
| GHCR 镜像 | `ghcr.io/misonl/new-api:v1.2.1`，index digest `sha256:3bc46d1b...`，amd64 manifest `sha256:fbcafd84...` |
| OCI revision | `bce3ba8f51f687f07dedd10f73e07ccec04e3536`，与 build-info 一致 |

发布矩阵新增 `new-api_1.2.1_macos_amd64` 与 `new-api_1.2.1_windows_arm64.exe`，校验和文件同时覆盖两个新产物。下载后 `file` 与 `shasum -c` 验证：Mach-O 64-bit x86_64、PE32+ AArch64，校验和全部 OK。

`b6c485d25..v1.2.1` 的非文档/CI 改动只有 `VERSION`、前端与桌面壳的版本清单、`makefile`、`.editorconfig`；网关运行时代码没有变化。

## 构建与测试

| 检查 | 结果 |
| --- | --- |
| `node --test scripts/version.test.mjs scripts/changelog.test.mjs` | 31/31 通过 |
| `make verify-versioning` | VERSION 与全部清单一致，CHANGELOG 结构有效 |
| `go vet ./...` | 退出码 0 |
| `go test -count=1 ./controller ./model ./relay/common ./relay/helper ./service` | 全部 ok |
| `scripts/go-test-all.sh -count=1`（无真实 DB） | 70 个包 ok；47 个 DB 用例跳过 |
| 同上，设置 `NEW_API_TEST_POSTGRES_DSN` / `NEW_API_TEST_POSTGRES_LOG_DSN` 指向隔离库 | 退出码 0；PostgreSQL 迁移锁用例实际执行，剩余 43 个跳过均为 MySQL 或无 DSN 场景 |
| `web/default`：lint、typecheck、build | 全部退出码 0 |
| `web/classic`：lint、test、test:node、build | 全部退出码 0 |
| macOS Intel / Windows ARM64 交叉编译 | 本机产出 Mach-O x86_64 与 PE32+ AArch64 并可执行 `--build-info` |

未覆盖：MySQL 语义用例（本机无独立 MySQL 测试库）、Windows/Ubuntu GUI 运行验证。

## 隔离开发环境

镜像 `new-api-local:dev` 由 `scripts/build-docker-local.sh` 从干净工作区构建，build-info 为 `v1.2.1` / `bce3ba8f5`。容器重建后：

- 迁移：`database migration finished: main in 15.068s`，无错误；61 张表。
- `/api/status`：`version=v1.2.1`、`theme=classic`。
- `docker top`：`/new-api` 进程 uid 1000。
- classic 首页与 `/assets/index-Wt2oC3Ze.js` 均 200；`/api/pricing` 200（356 个模型）。
- 管理端会话（临时设置密码、验证后按原哈希还原）：`/api/user/self`、`/api/channel/`、`/api/log/`、`/api/option/`、`/api/user/`、`/api/models` 均 200 且 `success=true`。
- 中继端到端：临时插入假上游渠道与 V2 路由能力，非流式 200，流式 SSE 含内容块、usage 与 `[DONE]`；2 条日志、976 quota、14/12 tokens 落库；随后删除假渠道并重启，环境恢复干净。

## 正式环境升级

基线（升级前）：

- 镜像 `new-api-local:prod-b6c485d25`，digest `sha256:dde98812...`。
- build-info `v1.1.0` / `b6c485d25`；容器 healthy、重启 0、无 OOM；`13000` 与 `3000` 探针均 200。
- 主题 `classic`；classic 产物哈希 `index-Wt2oC3Ze.js` 与 v1.2.1 一致。

备份与回滚：

- 逻辑备份 373MB：`~/.new-api-backups/20261214T154651Z/new-api.dump`（自定义格式，420 个 TOC 条目、50 个 TABLE DATA）。
- 隔离库恢复抽样：50 张表恢复，users 4、channels 68、tokens 10、abilities 1315，与生产完全一致。
- Time Machine 对 data、logs、备份目录均为 Included；`/Volumes/Work` 剩 1.3TiB。
- 上一镜像、容器 inspect、渲染后的 Compose、`.env` 快照均保存在同一备份目录。
- 回滚：把 `NEW_API_IMAGE` 恢复为 `new-api-local:prod-b6c485d25`，再执行同一 `compose up -d --no-deps new-api`。

升级结果：

- `.env` 的 `NEW_API_IMAGE` 固定为 digest：`ghcr.io/misonl/new-api:v1.2.1@sha256:3bc46d1b...`。
- 容器 healthy、重启 0、无 OOM；build-info `v1.2.1` / `bce3ba8f5`。
- `docker top`：服务进程 uid 1000。
- 迁移 `main in 942ms`、`main-log-cleanup in 2ms`，无错误；ready 1145ms。
- `13000`、`3000` 探针 200；主题仍为 classic；`index-Wt2oC3Ze.js` 200。
- 数据量不变：users 4、channels 68、abilities 1315；logs 3,177,455。

## 保留项与风险

- MySQL 方言语义本轮未跑；需要时用独立测试库补 `NEW_API_TEST_MYSQL_DSN`。
- 桌面端 MyGo 迁移只完成阶段 A 与阶段 B 的 Task 6-9；Task 10-16、三平台 GUI 验证矩阵和更新密钥配置尚未完成，`desktop/tauri-app` 保持不动。
- 隔离开发库口令在一次命令拼写错误中出现在本地终端输出（仅该隔离库，非正式环境）；建议轮换 `DEV_POSTGRES_PASSWORD` 并同步 `DEV_SQL_DSN`。
