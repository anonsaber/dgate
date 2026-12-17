#!/usr/bin/env bash
set -euo pipefail

# dgate Git pre-push hook.
#
# Install globally:
#   git config --global core.hooksPath ~/.git-hooks
#   cp hooks/git-pre-push.sh ~/.git-hooks/pre-push && chmod +x ~/.git-hooks/pre-push
#
# Chain order:
#   1. A preserved previous global hook (<hooksPath>/pre-push.dgate-orig), if present
#   2. The repository's own pre-push hook (.git/hooks/pre-push), unless it is this file
#   3. dgate itself

export PATH="$HOME/.local/bin:$PATH"

UPSTREAM="$(git rev-parse --abbrev-ref --symbolic-full-name '@{u}' 2>/dev/null || true)"

# Buffer stdin once so every chained hook can read the full ref list.
STDIN_BUFFER=""
if [ ! -t 0 ]; then
  STDIN_BUFFER="$(cat)"
fi

replay_stdin() {
  # Replay the buffered ref lines with a trailing newline so `while read`
  # loops in chained hooks receive every line.
  if [ -n "$STDIN_BUFFER" ]; then
    printf '%s\n' "$STDIN_BUFFER"
  fi
}

run_hook() {
  # Run an executable hook with the buffered stdin; absent hooks are skipped.
  local hook="$1"
  shift
  [ -x "$hook" ] || return 0
  replay_stdin | "$hook" "$@"
}

HOOK_DIR="$(cd "$(dirname "$0")" && pwd -P)"

# 1. Preserved previous global hook, if any.
if [ -x "${HOOK_DIR}/pre-push.dgate-orig" ]; then
  run_hook "${HOOK_DIR}/pre-push.dgate-orig" "$@" || exit $?
fi

# 2. Repository-local pre-push hook (skip if it resolves to this very file).
GIT_COMMON_DIR="$(git rev-parse --git-common-dir 2>/dev/null || true)"
if [ -n "$GIT_COMMON_DIR" ] && [ -x "${GIT_COMMON_DIR}/hooks/pre-push" ]; then
  REPO_HOOK_DIR="$(cd "${GIT_COMMON_DIR}/hooks" && pwd -P)"
  if [ "${HOOK_DIR}/$(basename "$0")" != "${REPO_HOOK_DIR}/pre-push" ]; then
    run_hook "${GIT_COMMON_DIR}/hooks/pre-push" "$@" || exit $?
  fi
fi

# 3. Finally run dgate.
if [ -n "$UPSTREAM" ]; then
  exec dgate --range "${UPSTREAM}..HEAD"
elif git rev-parse --verify -q HEAD~1 >/dev/null 2>&1; then
  exec dgate --range "HEAD~1..HEAD"
else
  exec dgate
fi
