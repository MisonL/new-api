#!/usr/bin/env sh
set -eu

image="${1:-${NEW_API_IMAGE:-new-api-local:prod-main}}"
version="$(tr -d '\n\r' < VERSION)"
commit="$(git rev-parse HEAD)"
if ! git diff --quiet || ! git diff --cached --quiet || [ -n "$(git ls-files --others --exclude-standard)" ]; then
  commit="${commit}-dirty"
fi
build_date="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
source_url="${SOURCE_URL:-https://github.com/MisonL/new-api}"

# 构建容器不继承宿主的代理环境：外网不可直连时需要把代理显式传进 build，
# 否则 go mod 下载与前端依赖安装会挂在直连超时上。
proxy_build_args=""
if [ -n "${HTTP_PROXY:-}" ]; then
  proxy_build_args="${proxy_build_args} --build-arg HTTP_PROXY=${HTTP_PROXY}"
fi
if [ -n "${HTTPS_PROXY:-}" ]; then
  proxy_build_args="${proxy_build_args} --build-arg HTTPS_PROXY=${HTTPS_PROXY}"
fi
if [ -n "${NO_PROXY:-}" ]; then
  proxy_build_args="${proxy_build_args} --build-arg NO_PROXY=${NO_PROXY}"
fi

docker build \
  ${proxy_build_args} \
  --build-arg APP_VERSION="$version" \
  --build-arg EFFECTIVE_APP_VERSION="$version" \
  --build-arg VCS_REF="$commit" \
  --build-arg BUILD_DATE="$build_date" \
  --build-arg SOURCE_URL="$source_url" \
  --build-arg GOPROXY="${GOPROXY:-https://proxy.golang.org,direct}" \
  -t "$image" \
  .

echo "built image=$image version=$version commit=$commit date=$build_date"
