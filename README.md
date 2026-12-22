# new-api

[![Version](https://img.shields.io/github/v/tag/MisonL/new-api?label=version)](./VERSION)
[![License](https://img.shields.io/badge/license-AGPL--3.0-green.svg)](./LICENSE)
[![Go](https://img.shields.io/badge/Go-1.27.5-00ADD8.svg)](./go.mod)
[![Docker](https://img.shields.io/badge/Docker-ready-2496ED.svg)](./docker-compose.yml)

可自托管的大模型 API 网关：聚合 OpenAI、Claude、Gemini、Azure、AWS Bedrock 等上游渠道，对外提供统一鉴权、计费、限流、日志和管理后台。

![New API 首页预览](docs/images/readme-home-preview.png)

## 相对上游的功能差异

本仓库基于 [QuantumNous/new-api](https://github.com/QuantumNous/new-api) 独立演进，保留 AGPL 许可与上游来源说明。相较上游原版的主要差异汇总如下：

- **部署与形态**
  - 双前端：`web/classic`（Semi Design）与 `web/default`（Rsbuild + Tailwind/Radix），可按 `theme.frontend` 切换
  - MyGo 桌面客户端：内置 sidecar、独立数据目录、Redis 共享的 OAuth handoff、签名自动更新
  - 完全隔离开发环境与双重阻断的只读前端联调代理
- **渠道与接入**
  - Header Profile 请求头策略体系、AI Coding CLI 预置与 Codex 动态头三档透传（自动 / 只用模板值 / 透传）
  - 渠道级 `max_prompt_tokens`
  - 路由 Scope v2：权重、优先级、并发与锁定
  - 渠道模型测试运行配置
  - Codex 本地压缩请求入口
- **协议与中继**
  - 流式中断语义与首帧前跨渠道重试
  - 加密推理回放能力观测与诊断
- **内置搜索**
  - 29 个搜索后端：SearXNG 三态、Bing/DDG 免费抓取、免 key 与付费 API、模型内置引擎（只取 citations）
  - 回退链、失败分类与冷却、auto/multi 路由、进程内缓存（默认关闭、按用户隔离）
  - 通道 A（Kimi/Codex/CCR 兼容端点）、通道 B Claude 边车仿真、通道 D 原生 `/v1/search*`
  - 搜索计费走工具定价（`billing_tool_name`），管理端设置页含引擎测试、SearXNG 实例探测与引擎手册
- **计费与结算**
  - 预扣费与结算会话，退款与重放可正确归零
  - 配额退款账本与任务计费退款，支持跨重启恢复
  - 模型价格维护与历史金额修正，见 [定价维护](docs/operations/pricing-maintenance.md)
- **账户与认证**
  - 企业 SSO：CAS、JWT Direct、Trusted Header
  - 邀请记录、充值返利、邀请额度划转与礼品码，见 [说明](docs/operations/invitation-rebate-gift-code.md)
- **运维与质量**
  - 日志保留策略与管理端立即清理
  - 生产发布使用 `prod-env-exact` 固定变量并比对 `build-info`
  - CI 覆盖 lint/typecheck/build/单测、乱序遍历、`-race`、`govulncheck`、relaykit 引用、版本与 CHANGELOG 校验

## 这是什么

把多个上游模型、渠道 Key、价格策略和用户额度统一放进一个后台，对外只暴露一套兼容 OpenAI 的 API。支持 OpenAI Chat/Responses、Claude、Gemini 等协议转换，支持 SQLite、MySQL、PostgreSQL 三种数据库，可单机部署也可多实例共享 Redis 运行。

适合需要统一管理多家模型供应商的团队与内部平台：统一入口、统一鉴权、统一计费、统一审计，同时保留自托管与二次开发能力。

## Quick Start

使用根目录 Compose 启动前，需要显式填写数据库、Redis 和应用密钥，缺失或为空会被拒绝启动。

```bash
git clone https://github.com/MisonL/new-api.git
cd new-api
cp .env.example .env
```

在 `.env` 中设置以下变量。四个 secret/password 请使用随机值，`SQL_DSN` 与 `REDIS_CONN_STRING` 中的密码必须与对应变量一致：

```dotenv
SESSION_SECRET=replace-with-stable-secret
CRYPTO_SECRET=replace-with-stable-secret
POSTGRES_PASSWORD=replace-with-a-local-postgres-password
REDIS_PASSWORD=replace-with-a-local-redis-password
SQL_DSN=postgresql://root:replace-with-a-local-postgres-password@postgres:5432/new-api
REDIS_CONN_STRING=redis://:replace-with-a-local-redis-password@redis:6379/0
```

示例值不可用于正式环境。可用 `openssl rand -hex 32` 生成随机值，再同步替换 DSN 中的密码。

```bash
docker compose up -d
curl -fsS http://127.0.0.1:3000/api/status
```

启动后访问 `http://127.0.0.1:3000`。不要把试运行环境指向生产数据库或生产数据目录；需要保留数据时先备份 `.env`、数据目录和数据库卷。

## Release 安装

- 下载：[Releases](https://github.com/MisonL/new-api/releases)
- 后端二进制：`new-api_<version>_<os>_<arch>[.exe]`
- 桌面客户端：macOS `new-api-desktop-<version>-<arch>.dmg`、Windows `new-api-desktop-setup-<version>-<arch>.exe`、Linux `new-api-desktop-<version>-linux-<arch>.tar.gz`（以及 `.deb`、`.rpm`）
- 校验文件：`new-api_<version>_checksums_<os>.txt`、桌面发布 `SHA256SUMS`

`<version>` 为下载到的版本号（去掉 `v` 前缀，当前值以 [VERSION](./VERSION) 为准）。例如：

```bash
chmod +x ./new-api_<version>_linux_amd64
export SESSION_SECRET='replace-with-stable-secret'
export CRYPTO_SECRET='replace-with-stable-secret'
./new-api_<version>_linux_amd64 --port 3000 --log-dir ./logs
```

## 配置

| 变量 | 用途 | 备注 |
| --- | --- | --- |
| `SESSION_SECRET` | 会话签名密钥 | 必填，必须稳定 |
| `CRYPTO_SECRET` | 敏感数据加密密钥 | 必填，必须稳定 |
| `SQL_DSN` | 数据库连接 | Compose 必填；独立二进制未设置时使用 SQLite |
| `POSTGRES_PASSWORD` | PostgreSQL 密码 | Compose 必填，须与 DSN 一致 |
| `REDIS_CONN_STRING` | Redis 连接 | Compose 必填；独立二进制可选 |
| `REDIS_PASSWORD` | Redis 密码 | Compose 必填，须与连接串一致 |
| `NEW_API_IMAGE` | Docker 镜像 | 正式部署固定版本 |
| `NEW_API_PORT_MAPPING` | 端口映射 | 默认 `3000:3000` |
| `NEW_API_DATA_DIR` / `NEW_API_LOG_DIR` | 数据/日志目录 | 建议显式设置 |

## 开发

```bash
go test ./controller ./model ./relay/common ./relay/helper ./service
cd web/default && bun install && bun run lint && bun run typecheck && bun run build
```

隔离开发环境与只读前端联调的启动方式见 [开发规则](AGENTS.md) 与 [文档索引](docs/README.md)。

`VERSION` 是唯一版本来源，改动后的检查与发布步骤见 [Contributing](CONTRIBUTING.md)；日常一条命令足够：

```bash
make verify-versioning
```

## 文档

- [文档索引](docs/README.md)：部署、运维、架构与审计记录的入口
- [变更记录](CHANGELOG.md) 与 [版本管理与发布流程](docs/operations/release-process.md)
- [定价维护](docs/operations/pricing-maintenance.md)
- [内置搜索后端部署与配置](docs/operations/search-backend.md)
- [生产发布门禁](docs/operations/new-api-production-release-gates.md)
- [渠道高级配置](docs/channel/)：Header Profile、模型测试运行配置等

## 许可

本项目采用 [AGPL-3.0](./LICENSE) 许可，基于 [QuantumNous/new-api](https://github.com/QuantumNous/new-api) 独立维护，保留其许可与版权声明。
