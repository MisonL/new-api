# syntax=docker/dockerfile:1.7
ARG APP_VERSION=unknown
ARG EFFECTIVE_APP_VERSION=${APP_VERSION}
ARG VCS_REF=unknown
ARG BUILD_DATE=unknown
ARG SOURCE_URL=https://github.com/MisonL/new-api

FROM oven/bun:1.4.5@sha256:3aa040e5445efa09d75bb428a64ba50db13e2b3ac9b6b0c7f145615f62b2ee18 AS builder

WORKDIR /build
COPY web/default/package.json .
COPY web/default/bun.lock .
RUN --mount=type=cache,id=new-api-bun-install,target=/root/.bun/install/cache,sharing=locked \
    bun install --frozen-lockfile
COPY ./web/default .
COPY ./web/scripts /scripts
COPY ./VERSION .
COPY ./scripts/write-frontend-release-metadata.sh /scripts/write-frontend-release-metadata.sh
COPY ./scripts/frontend-bundle-versions.mjs /scripts/frontend-bundle-versions.mjs
ARG APP_VERSION=unknown
ARG EFFECTIVE_APP_VERSION=${APP_VERSION}
ARG VCS_REF=unknown
ARG BUILD_DATE=unknown
RUN VERSION_VALUE="${EFFECTIVE_APP_VERSION}"; \
    if [ -z "$VERSION_VALUE" ] || [ "$VERSION_VALUE" = "unknown" ]; then VERSION_VALUE="${APP_VERSION}"; fi; \
    if [ -z "$VERSION_VALUE" ] || [ "$VERSION_VALUE" = "unknown" ]; then echo "EFFECTIVE_APP_VERSION or APP_VERSION build arg is required" >&2; exit 1; fi; \
    DISABLE_ESLINT_PLUGIN='true' VITE_REACT_APP_VERSION="$VERSION_VALUE" bun run build && \
    bun /scripts/frontend-bundle-versions.mjs --root /build --only web/default --dist-dir dist --modules-dir node_modules && \
    sh /scripts/write-frontend-release-metadata.sh default dist "$VERSION_VALUE" "$VCS_REF" "$BUILD_DATE"

FROM oven/bun:1.4.5@sha256:3aa040e5445efa09d75bb428a64ba50db13e2b3ac9b6b0c7f145615f62b2ee18 AS builder-classic

WORKDIR /build
COPY web/classic/package.json .
COPY web/classic/bun.lock .
RUN --mount=type=cache,id=new-api-bun-install,target=/root/.bun/install/cache,sharing=locked \
    bun install --frozen-lockfile
COPY ./web/classic .
COPY ./web/scripts /scripts
COPY ./VERSION .
COPY ./scripts/write-frontend-release-metadata.sh /scripts/write-frontend-release-metadata.sh
COPY ./scripts/frontend-bundle-versions.mjs /scripts/frontend-bundle-versions.mjs
ARG APP_VERSION=unknown
ARG EFFECTIVE_APP_VERSION=${APP_VERSION}
ARG VCS_REF=unknown
ARG BUILD_DATE=unknown
RUN VERSION_VALUE="${EFFECTIVE_APP_VERSION}"; \
    if [ -z "$VERSION_VALUE" ] || [ "$VERSION_VALUE" = "unknown" ]; then VERSION_VALUE="${APP_VERSION}"; fi; \
    if [ -z "$VERSION_VALUE" ] || [ "$VERSION_VALUE" = "unknown" ]; then echo "EFFECTIVE_APP_VERSION or APP_VERSION build arg is required" >&2; exit 1; fi; \
    DISABLE_ESLINT_PLUGIN='true' VITE_REACT_APP_VERSION="$VERSION_VALUE" bun run build && \
    bun /scripts/frontend-bundle-versions.mjs --root /build --only web/classic --dist-dir dist --modules-dir node_modules && \
    sh /scripts/write-frontend-release-metadata.sh classic dist "$VERSION_VALUE" "$VCS_REF" "$BUILD_DATE"

FROM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS builder2
ENV GO111MODULE=on CGO_ENABLED=0

ARG TARGETOS
ARG TARGETARCH
ARG APP_VERSION=unknown
ARG EFFECTIVE_APP_VERSION=${APP_VERSION}
ARG VCS_REF=unknown
ARG BUILD_DATE=unknown
ARG SOURCE_URL=https://github.com/MisonL/new-api
ARG GOPROXY=https://proxy.golang.org,direct
ENV GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64}
ENV GOPROXY=${GOPROXY}
ENV GOEXPERIMENT=greenteagc

WORKDIR /build

COPY go.mod go.sum ./
# 根 go.mod 以本地 replace 引用 ./relaykit，go mod download 需要先看到该模块的
# go.mod/go.sum。
COPY relaykit/go.mod relaykit/go.sum ./relaykit/
RUN --mount=type=cache,id=new-api-go-mod,target=/go/pkg/mod,sharing=locked \
    go mod download

COPY main.go VERSION ./
COPY common ./common
COPY constant ./constant
COPY controller ./controller
COPY dto ./dto
COPY i18n ./i18n
COPY logger ./logger
COPY middleware ./middleware
COPY model ./model
COPY oauth ./oauth
COPY pkg ./pkg
COPY relay ./relay
COPY relaykit ./relaykit
COPY router ./router
COPY service ./service
COPY setting ./setting
COPY types ./types
COPY --from=builder /build/dist ./web/default/dist
COPY --from=builder-classic /build/dist ./web/classic/dist
RUN --mount=type=cache,id=new-api-go-mod,target=/go/pkg/mod,sharing=locked \
    --mount=type=cache,id=new-api-go-build,target=/root/.cache/go-build,sharing=locked \
    VERSION_VALUE="${EFFECTIVE_APP_VERSION}"; \
    if [ -z "$VERSION_VALUE" ] || [ "$VERSION_VALUE" = "unknown" ]; then VERSION_VALUE="${APP_VERSION}"; fi; \
    if [ -z "$VERSION_VALUE" ] || [ "$VERSION_VALUE" = "unknown" ]; then echo "EFFECTIVE_APP_VERSION or APP_VERSION build arg is required" >&2; exit 1; fi; \
    go build -ldflags "-s -w -X 'github.com/QuantumNous/new-api/common.Version=${VERSION_VALUE}' -X 'github.com/QuantumNous/new-api/common.BuildCommit=${VCS_REF}' -X 'github.com/QuantumNous/new-api/common.BuildDate=${BUILD_DATE}' -X 'github.com/QuantumNous/new-api/common.BuildSource=${SOURCE_URL}'" -o new-api

FROM alpine:3.25.0@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc

ARG APP_VERSION=unknown
ARG EFFECTIVE_APP_VERSION=${APP_VERSION}
ARG VCS_REF=unknown
ARG BUILD_DATE=unknown
ARG SOURCE_URL=https://github.com/MisonL/new-api

LABEL org.opencontainers.image.title="new-api" \
      org.opencontainers.image.description="Unified AI gateway" \
      org.opencontainers.image.source="${SOURCE_URL}" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.created="${BUILD_DATE}" \
      org.opencontainers.image.version="${EFFECTIVE_APP_VERSION}"

RUN apk upgrade --no-cache \
    && apk add --no-cache ca-certificates tzdata su-exec \
    && update-ca-certificates

COPY --from=builder2 /build/new-api /
# 运行时以非 root 运行；属主交接逻辑见 deploy/docker/entrypoint.sh。
# /data 是 WORKDIR（SQLite、pprof 默认落点），/app/logs 是 compose 的日志目录。
COPY deploy/docker/entrypoint.sh /entrypoint.sh
RUN chmod 0755 /entrypoint.sh \
    && addgroup -g 1000 newapi \
    && adduser -D -u 1000 -G newapi newapi \
    && mkdir -p /data /app/logs \
    && chown -R 1000:1000 /data /app/logs
EXPOSE 3000
WORKDIR /data
ENTRYPOINT ["/entrypoint.sh"]
