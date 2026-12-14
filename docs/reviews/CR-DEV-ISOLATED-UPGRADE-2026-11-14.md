# CR-DEV-ISOLATED-UPGRADE-2026-11-14

## 0. 采样与基线

- 采样时间：2026-11-14 09:45（容器启动时间，宿主机本地时区）。
- 升级目标：`dev` 分支 `HEAD` = `f333aa597`（本轮最后提交，含 `CR-REMAINING-ITEMS-2026-11-14.md` 的四项修复）。
- 升级前容器 `new-api-dev-isolated-new-api-1` 运行 `commit=977a9d75b…-dirty`（2026-11-11 构建，该提交不在当前分支历史中）。

## 1. 操作与结果

```bash
# 1. 基础镜像先补齐（Docker 守护进程首次构建时拉取 token 超时，应用层代理正常）
docker pull oven/bun:1.4.3
docker pull golang:1.27.4-alpine
docker pull alpine:3.22.6

# 2. 构建（本机构建需要走宿主机代理）
HTTPS_PROXY=http://host.docker.internal:7890 HTTP_PROXY=http://host.docker.internal:7890 \
  scripts/build-docker-local.sh new-api-local:dev

# 3. 重建容器
docker compose -f deploy/compose/dev-isolated.yml \
  --env-file deploy/env/dev-isolated.env up -d --no-deps --force-recreate new-api
```

| 检查 | 结果 |
| --- | --- |
| `git rev-parse HEAD` | `f333aa59763737e50967d4bea9efbb3844c7ae6e` |
| `docker exec … /new-api --build-info` | `commit=f333aa59763737e50967d4bea9efbb3844c7ae6e-dirty`，`date=2026-11-14T01:16:12Z` |
| 容器健康 | `healthy`（约 1 分钟内） |
| `curl http://127.0.0.1:3001/api/status` | 200，`success:true`，`version=v1.1.0`，`theme=classic` |
| 启动迁移 | `database migration finished: main in 10.62s`，无错误行 |
| 存量数据 | `quota_data` 3183 行不变，`uk_qdt_bucket` 索引仍在，`users` 10 行 |

## 2. 边界

- `-dirty` 后缀来自工作区另一个会话的未跟踪文件 `setting/sensitive_test.go`；该文件是 `_test.go`，
  不参与镜像编译。源码本身相对 `HEAD` 无改动。
- Docker 构建缓存在本轮清理时已清空，首次构建为全量重建；构建日志中的 token 超时发生在
  `docker pull` 之前（BuildKit 自行解析元数据），补齐本地镜像后构建成功。
- 未验证的：前端 UI 行为（未开浏览器逐页核对）；正式环境未改动。
