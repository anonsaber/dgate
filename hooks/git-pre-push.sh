#!/usr/bin/env bash
set -euo pipefail

# Universal Git pre-push hook for dgate
# Install globally:
#   git config --global core.hooksPath ~/.git-hooks
#   cp hooks/git-pre-push.sh ~/.git-hooks/pre-push && chmod +x ~/.git-hooks/pre-push

UPSTREAM="$(git rev-parse --abbrev-ref --symbolic-full-name '@{u}' 2>/dev/null || true)"
if [ -n "$UPSTREAM" ]; then
  exec dgate --range "${UPSTREAM}..HEAD"
else
  exec dgate --range "HEAD~1..HEAD"
fi
