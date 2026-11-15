#!/usr/bin/env bash
# go-test-all.sh 的路径过滤是两套实现（rg 分支的 -g 排除与无 rg 分支的 grep），
# 两者必须对同一文件集给出一致结论，否则「没有 rg」的环境会静默少测。
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SCRIPT="$ROOT_DIR/scripts/go-test-all.sh"
TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/new-api-go-test-all-filter.XXXXXX")"
trap 'rm -rf "$TMP_DIR"' EXIT

# 复用脚本里的过滤函数，避免测试与实现各写一份正则。
eval "$(sed -n '/^filter_non_source()/,/^}/p' "$SCRIPT")"

fixture="$TMP_DIR/files.txt"
cat >"$fixture" <<'PATHS'
relay/channel/openai/relay.go
service/_internal/helper.go
pkg/billingexpr/_gen/expr.go
model/testdata/fixture.go
web/default/node_modules/pkg/index.go
web/classic/dist/assets.go
PATHS

filtered="$(filter_non_source <"$fixture")"
expected="relay/channel/openai/relay.go
service/_internal/helper.go
pkg/billingexpr/_gen/expr.go"

if ! diff -u <(printf '%s\n' "$expected") <(printf '%s\n' "$filtered"); then
  echo "filter_non_source 结果与预期不一致" >&2
  exit 1
fi

echo "go-test-all filter ok"
