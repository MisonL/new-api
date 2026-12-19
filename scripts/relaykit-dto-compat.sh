#!/usr/bin/env bash
# Flatten the local dto and the relaykit dto from git, then compare them
# across every dimension a name-only field diff misses. Run it after bumping
# the pinned upstream relaykit commit to see exactly what widened.
#
# Usage:
#   scripts/relaykit-dto-compat.sh [--strict] [--markdown]
#
# --strict exits non-zero unless the counts match the expectation recorded in
# the design doc (section 12.0.6). Use it in CI once the relaykit module lands.
#
# Local side is read from HEAD, never the worktree: other sessions edit this
# checkout concurrently, and a worktree read would move the numbers under us.
set -euo pipefail

# 阶段 2 把宿主 dto 的协议面整体搬进了 relaykit/dto，宿主 dto 只剩 6 个文件
# （midjourney/suno/task/video/opaque request + Request 接口）。本地侧若继续取
# HEAD，比较对象就从「合并前的宿主 dto 全量」退化成「合并后剩下的骨架」，七维
# 计数会变成 (0,0,0,7,0,0,0) 而不再表示任何东西。所以本地侧冻结在合并前的最后一
# 个提交：这个快照就是设计文档 12.0.6/12.0.8 记录合并面时用的那一份，钉住它才
# 让「上游一动就报警」成立（KIT_REF 换新锚点时，计数变化即上游相对我们合并源的漂移）。
# 想复现「合并后我们的 dto 相对上游的分叉面」，改用本地侧也指 relaykit：
#   LOCAL_REF=HEAD LOCAL_DIR=relaykit/dto scripts/relaykit-dto-compat.sh
# 该口径的当前计数记录在 relaykit/LOCAL_PATCHES.md 第三节。
PRE_MERGE_SNAPSHOT="c375b094ba42f3b479bb967a25330a255e562938"
LOCAL_REF="${LOCAL_REF:-$PRE_MERGE_SNAPSHOT}"
# 上游侧默认取 relaykit/VERSION 记录的钉点，而不是会漂移的 upstream/main：
# strict 模式比对的是设计稿 12.0.6 记录的期望计数，那份计数是在钉点上算出来的，
# 用 upstream/main 比会在上游一有提交就误报（fieldSet 33 -> 40）。
KIT_PIN="$(sed -n 's/^commit:[[:space:]]*//p' relaykit/VERSION | head -n 1)"
KIT_REF="${KIT_REF:-${KIT_PIN:-upstream/main}}"
LOCAL_DIR="${LOCAL_DIR:-dto}"
KIT_DIR="${KIT_DIR:-relaykit/dto}"

repo_root="$(git rev-parse --show-toplevel)"
cd "$repo_root"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
trap 'rm -rf "$tmp"; exit 130' INT
trap 'rm -rf "$tmp"; exit 143' TERM

dump_tree() {
  local ref="$1" dir="$2" out="$3"
  mkdir -p "$out"
  local count=0
  while IFS= read -r f; do
    case "$f" in
      *_test.go) continue ;;
      *.go) ;;
      *) continue ;;
    esac
    git show "$ref:$f" > "$out/$(basename "$f")"
    count=$((count + 1))
  done < <(git ls-tree -r --name-only "$ref" -- "$dir/")
  if [ "$count" -eq 0 ]; then
    echo "no Go sources found at $ref:$dir" >&2
    exit 1
  fi
  echo "$count"
}

local_count="$(dump_tree "$LOCAL_REF" "$LOCAL_DIR" "$tmp/local")"
kit_count="$(dump_tree "$KIT_REF" "$KIT_DIR" "$tmp/kit")"
echo "local=$LOCAL_REF:$LOCAL_DIR ($local_count files)  kit=$KIT_REF:$KIT_DIR ($kit_count files)" >&2

args=(-local "$tmp/local" -kit "$tmp/kit")
for a in "$@"; do
  case "$a" in
    --strict) args+=(-strict) ;;
    --markdown) args+=(-format markdown) ;;
    *) echo "unknown flag: $a" >&2; exit 2 ;;
  esac
done

# The tool is its own module so it stays out of the root module's ./... build;
# run it from its directory.
cd "$repo_root/tools/relaykit-dto-compat"
go run . "${args[@]}"
