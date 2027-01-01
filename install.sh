#!/usr/bin/env bash
set -euo pipefail

# dgate installer — download the dgate binary and wire it into your tools.
#
# One-line usage:
#   curl -fsSL https://raw.githubusercontent.com/anonsaber/dgate/main/install.sh | bash
#
# Environment variables:
#   DGATE_VERSION         Pin a release tag (e.g. v1.0.0); skips release lookup.
#   DGATE_BASE_URL        Download base override (default:
#                         https://github.com/anonsaber/dgate/releases/download).
#                         "<base>/<version>/dgate-<os>-<arch>" and
#                         "<base>/<version>/SHA256SUMS.txt" are fetched from it;
#                         if the version path 404s, "<base>/dgate-<os>-<arch>"
#                         and "<base>/SHA256SUMS.txt" are tried (flat layout).
#   DGATE_API_URL         GitHub API base override (default: https://api.github.com)
#   DGATE_INSTALL_DIR      Binary install directory (default: ~/.local/bin)
#   DGATE_NONINTERACTIVE  Set to y/1 to run fully non-interactive: every
#                         optional prompt takes its safe default (skip).
#   DGATE_INSTALL_AGY     Antigravity hook answer override (y/n)
#   DGATE_INSTALL_CLAUDE  Claude Code hook answer override (y/n)
#   DGATE_INSTALL_CODEX   Codex CLI hook answer override (y/n)
#   DGATE_INSTALL_GIT     Global Git pre-push hook answer override (y/n)
#   DGATE_ENABLE_LAYER2   Enable Layer 2 reminders answer override (y/n)
#   DGATE_GEMINI_API_KEY  Google AI Studio API key; when set, Layer 2 is
#                         enabled with this key without prompting for it. The
#                         key is written to ~/.config/dgate/.env (mode 600),
#                         never to config.toml.
#   DGATE_SKIP_LAYER2_CHECK  Set to 1/y to skip the post-install live
#                         Layer 2 API key verification probe.

REPO_SLUG="anonsaber/dgate"
GITHUB_API="${DGATE_API_URL:-https://api.github.com}"
RELEASE_BASE_URL="${DGATE_BASE_URL:-https://github.com/${REPO_SLUG}/releases/download}"

log() { printf '%s\n' "$*"; }
err() { printf 'Error: %s\n' "$*" >&2; }
die() { err "$*"; exit 1; }

# ---------------------------------------------------------------------------
# TTY handling: allow interactive prompts even when piped (curl | bash).
# Reads go to /dev/tty when stdin is not a TTY; if no TTY is available at
# all, every prompt takes its safe default (skip).
# ---------------------------------------------------------------------------
TTY_FD=""
if [ -t 0 ]; then
  TTY_FD="stdin"
elif [ -r /dev/tty ] && [ -w /dev/tty ] && (exec 3<>/dev/tty) 2>/dev/null; then
  exec 3<>/dev/tty
  TTY_FD="3"
fi

ask() {
  # ask "question" -> prints the raw typed answer (may be empty)
  local q="$1" ans=""
  if [ -z "$TTY_FD" ]; then
    printf '%s'
    return
  fi
  printf '%s' "$q" >&2
  if [ "$TTY_FD" = "stdin" ]; then
    IFS= read -r ans || ans=""
  else
    IFS= read -r ans <&3 || ans=""
  fi
  printf '%s' "$ans"
}

ask_secret() {
  # ask_secret "question" -> prints the answer without echoing it
  local q="$1" ans=""
  if [ -z "$TTY_FD" ]; then
    printf '%s'
    return
  fi
  printf '%s' "$q" >&2
  if [ "$TTY_FD" = "stdin" ]; then
    IFS= read -r -s ans || ans=""
  else
    IFS= read -r -s ans <&3 || ans=""
  fi
  printf '%s' "$ans"
}

yes_no() {
  # yes_no <env-value> <question> -> prints y or n (empty answer = n)
  local env_val="$1" q="$2" ans
  if [ -n "$env_val" ]; then
    case "$env_val" in
      y|Y|yes|Yes|YES) printf 'y'; return 0 ;;
      n|N|no|No|NO)    printf 'n'; return 0 ;;
      *) die "Invalid value for the corresponding DGATE_INSTALL_* / DGATE_ENABLE_LAYER2 variable: \"$env_val\" (expected y or n)" ;;
    esac
  fi
  if [ "${DGATE_NONINTERACTIVE:-}" = "y" ] || [ "${DGATE_NONINTERACTIVE:-}" = "Y" ] \
     || [ "${DGATE_NONINTERACTIVE:-}" = "1" ]; then
    printf 'n'
    return 0
  fi
  ans="$(ask "$q")"
  case "$ans" in
    y|Y|yes|Yes|YES) printf 'y' ;;
    *) printf 'n' ;;
  esac
}

# ---------------------------------------------------------------------------
# Platform detection
# ---------------------------------------------------------------------------
OS="$(uname -s)"
ARCH="$(uname -m)"
case "$OS" in
  Linux)  os="linux" ;;
  Darwin) os="darwin" ;;
  *) die "Unsupported operating system: $OS (supported: linux, darwin)" ;;
esac
case "$ARCH" in
  x86_64|amd64)   arch="amd64" ;;
  aarch64|arm64)  arch="arm64" ;;
  *) die "Unsupported architecture: $ARCH (supported: amd64, arm64)" ;;
esac
ASSET="dgate-${os}-${arch}"
log "==> Detected platform: ${os}/${arch}"

curl_fetch() {
  # curl_fetch <url> [extra curl args...]
  # Enforce HTTPS + TLS >= 1.2 for https:// URLs while still permitting
  # explicit http:// overrides (e.g. local mock servers in tests).
  local url="$1"
  shift
  case "$url" in
    https://*) curl -fsSL --proto '=https' --proto-redir '=https' --tlsv1.2 "$@" "$url" ;;
    http://*)  curl -fsSL "$@" "$url" ;;
    *)         die "Unsupported URL scheme: ${url} (expected https:// or http://)" ;;
  esac
}

# ---------------------------------------------------------------------------
# Version resolution: DGATE_VERSION > latest stable > latest pre-release
# ---------------------------------------------------------------------------
fetch_latest_release_tag() {
  # Try the latest stable release first; fall back to the newest release
  # (which may be a pre-release) when no stable release exists yet.
  local tag
  tag="$(curl_fetch "${GITHUB_API}/repos/${REPO_SLUG}/releases/latest" \
    -H 'Accept: application/vnd.github+json' 2>/dev/null \
    | extract_tag_single)" || tag=""
  if [ -n "$tag" ]; then
    printf '%s' "$tag"
    return 0
  fi
  printf '%s\n' "==> No stable release found; falling back to the latest pre-release" >&2
  tag="$(curl_fetch "${GITHUB_API}/repos/${REPO_SLUG}/releases?per_page=1" \
    -H 'Accept: application/vnd.github+json' 2>/dev/null \
    | extract_tag_first)" || tag=""
  if [ -n "$tag" ]; then
    printf '%s' "$tag"
  fi
}

extract_tag_single() {
  # {"tag_name": "v1.0.0"} -> v1.0.0
  if command -v python3 >/dev/null 2>&1; then
    python3 -c 'import json,sys
try:
    d = json.load(sys.stdin)
    t = d.get("tag_name", "") if isinstance(d, dict) else ""
except Exception:
    t = ""
print(t if t else "")' 2>/dev/null
  elif command -v jq >/dev/null 2>&1; then
    jq -r '.tag_name // empty' 2>/dev/null
  else
    sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -1
  fi
}

extract_tag_first() {
  # [{"tag_name": "v1.0.0-rc.1"}] -> v1.0.0-rc.1
  if command -v python3 >/dev/null 2>&1; then
    python3 -c 'import json,sys
try:
    d = json.load(sys.stdin)
    t = d[0].get("tag_name", "") if isinstance(d, list) and d else ""
except Exception:
    t = ""
print(t if t else "")' 2>/dev/null
  elif command -v jq >/dev/null 2>&1; then
    jq -r '.[0].tag_name // empty' 2>/dev/null
  else
    sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -1
  fi
}

VERSION="${DGATE_VERSION:-}"
if [ -z "$VERSION" ]; then
  log "==> Resolving latest release from GitHub"
  VERSION="$(fetch_latest_release_tag || true)"
fi
if [ -z "$VERSION" ]; then
  err "Could not resolve the latest ${REPO_SLUG} release."
  err "This may be a network problem or GitHub API rate limiting."
  err "Pin a version manually and retry, for example:"
  err "  DGATE_VERSION=v1.0.0 bash install.sh"
  exit 1
fi
case "$VERSION" in
  *..*|*/*)
    die "Invalid version tag: \"${VERSION}\" (must not contain '..' or '/')"
    ;;
esac
if [[ ! "$VERSION" =~ ^v[0-9A-Za-z._+-]+$ ]]; then
  die "Invalid version tag: \"${VERSION}\" (expected format like v1.0.0)"
fi
case "$VERSION" in
  *-*) log "==> Installing dgate ${VERSION} (pre-release)" ;;
  *)   log "==> Installing dgate ${VERSION}" ;;
esac

# ---------------------------------------------------------------------------
# Download and verify
# ---------------------------------------------------------------------------
DOWNLOAD_DIR="$(mktemp -d)"
trap 'rm -rf "$DOWNLOAD_DIR"' EXIT

curl_download() {
  # curl_download <output-file> <url> ; dies with a clear message on failure
  local out="$1" url="$2"
  if ! curl_fetch "$url" -o "$out"; then
    die "Failed to download ${url} (check your network, or pin DGATE_VERSION)"
  fi
}

if ! curl_fetch "${RELEASE_BASE_URL}/${VERSION}/${ASSET}" -o "${DOWNLOAD_DIR}/${ASSET}" 2>/dev/null; then
  # Flat layout (used by DGATE_BASE_URL test servers): assets at the root.
  log "==> Trying flat download layout at ${RELEASE_BASE_URL}"
  curl_download "${DOWNLOAD_DIR}/${ASSET}" "${RELEASE_BASE_URL}/${ASSET}"
fi
if ! curl_fetch "${RELEASE_BASE_URL}/${VERSION}/SHA256SUMS.txt" -o "${DOWNLOAD_DIR}/SHA256SUMS.txt" 2>/dev/null; then
  curl_download "${DOWNLOAD_DIR}/SHA256SUMS.txt" "${RELEASE_BASE_URL}/SHA256SUMS.txt"
fi

expected_hash="$(awk -v a="$ASSET" '$2 == a {print $1; exit}' "${DOWNLOAD_DIR}/SHA256SUMS.txt")"
if [ -z "$expected_hash" ]; then
  die "No SHA256 entry found for ${ASSET} in SHA256SUMS.txt; aborting"
fi
if command -v sha256sum >/dev/null 2>&1; then
  actual_hash="$(sha256sum "${DOWNLOAD_DIR}/${ASSET}" | awk '{print $1}')"
elif command -v shasum >/dev/null 2>&1; then
  actual_hash="$(shasum -a 256 "${DOWNLOAD_DIR}/${ASSET}" | awk '{print $1}')"
else
  die "Neither sha256sum nor shasum is available; cannot verify the download"
fi
if [ "$actual_hash" != "$expected_hash" ]; then
  die "SHA256 mismatch for ${ASSET}: expected ${expected_hash}, got ${actual_hash}; aborting before install"
fi
log "==> SHA256 verified OK (${actual_hash})"

# ---------------------------------------------------------------------------
# Install the binary
# ---------------------------------------------------------------------------
INSTALL_DIR="${DGATE_INSTALL_DIR:-$HOME/.local/bin}"
mkdir -p "$INSTALL_DIR"
mv "${DOWNLOAD_DIR}/${ASSET}" "${INSTALL_DIR}/dgate"
chmod 755 "${INSTALL_DIR}/dgate"
log "==> Installed dgate to ${INSTALL_DIR}/dgate"

case ":$PATH:" in
  *":${INSTALL_DIR}:"*) : ;;
  *)
    err ""
    err "NOTE: ${INSTALL_DIR} is not in your PATH. Add it to your shell profile, e.g.:"
    err "  echo 'export PATH=\"\$HOME/.local/bin:\$PATH\"' >> ~/.bashrc"
    ;;
esac

# ---------------------------------------------------------------------------
# JSON merge helpers (python3 preferred, jq fallback; never clobber on failure)
# ---------------------------------------------------------------------------
HAS_PYTHON3=0
HAS_JQ=0
command -v python3 >/dev/null 2>&1 && HAS_PYTHON3=1
command -v jq >/dev/null 2>&1 && HAS_JQ=1

json_validate() {
  local f="$1"
  if [ "$HAS_PYTHON3" -eq 1 ]; then
    python3 -c 'import json,sys; json.load(open(sys.argv[1]))' "$f" >/dev/null 2>&1
  elif [ "$HAS_JQ" -eq 1 ]; then
    jq -e . "$f" >/dev/null 2>&1
  else
    return 1
  fi
}

json_has_dgate_hooks() {
  # json_has_dgate_hooks <file> <mode> -> 0 if the file already contains all
  # required dgate hook entries (true no-op detection for idempotency).
  local file="$1" mode="$2"
  if [ "$HAS_PYTHON3" -eq 1 ]; then
    MERGE_MODE="$mode" python3 - "$file" <<'PYEOF'
import json, sys

mode = os_environ_mode = __import__("os").environ["MERGE_MODE"]
try:
    with open(sys.argv[1]) as f:
        data = json.load(f)
except Exception:
    sys.exit(1)
if not isinstance(data, dict):
    sys.exit(1)

def has_command(entries, command):
    return any(isinstance(e, dict) and e.get("command") == command for e in entries)

if mode == "antigravity":
    block = data.get("dgate")
    if not isinstance(block, dict):
        sys.exit(1)
    for event in ("SessionStart", "Stop"):
        entries = block.get(event)
        if not isinstance(entries, list) or not has_command(entries, "dgate hook agy"):
            sys.exit(1)
else:  # claude / codex
    hooks = data.get("hooks")
    if not isinstance(hooks, dict):
        sys.exit(1)
    for event, command in (("SessionStart", "dgate context"), ("Stop", "dgate")):
        entries = hooks.get(event)
        if not isinstance(entries, list):
            sys.exit(1)
        if not any(isinstance(m, dict) and isinstance(m.get("hooks"), list)
                   and has_command(m["hooks"], command) for m in entries):
            sys.exit(1)
sys.exit(0)
PYEOF
  else
    if [ "$mode" = "antigravity" ]; then
      jq -e '(.dgate // {} | .SessionStart // [] | map(select(.command? == "dgate hook agy")) | length) > 0
             and (.dgate // {} | .Stop // [] | map(select(.command? == "dgate hook agy")) | length) > 0' "$file" >/dev/null 2>&1
    else
      jq -e '(.hooks // {} | .SessionStart // [] | map(.hooks? // [] | map(select(.command? == "dgate context")) | length) | add // 0) > 0
             and (.hooks // {} | .Stop // [] | map(.hooks? // [] | map(select(.command? == "dgate")) | length) | add // 0) > 0' "$file" >/dev/null 2>&1
    fi
  fi
}

merge_json_hooks() {
  # merge_json_hooks <file> <mode>  (mode: antigravity | claude | codex)
  # Idempotent merge of the dgate hooks; creates a .bak of an existing file
  # and writes atomically (tmp + mv). Never modifies the file on any failure.
  local file="$1" mode="$2" tmp
  if [ "$HAS_PYTHON3" -eq 0 ] && [ "$HAS_JQ" -eq 0 ]; then
    err ""
    err "Neither python3 nor jq is available; cannot merge JSON config automatically."
    err "Please merge the dgate hooks into ${file} manually:"
    case "$mode" in
      antigravity) err "  template: https://github.com/${REPO_SLUG}/blob/main/hooks/antigravity-hooks.json" ;;
      claude)     err "  template: https://github.com/${REPO_SLUG}/blob/main/hooks/claude-settings.json" ;;
      codex)      err "  template: https://github.com/${REPO_SLUG}/blob/main/hooks/codex-hooks.json" ;;
    esac
    return 1
  fi
  if [ -f "$file" ]; then
    if ! json_validate "$file"; then
      err ""
      err "Existing ${file} is not valid JSON; leaving it untouched."
      err "Fix or remove it manually, then re-run the installer."
      return 1
    fi
  fi
  if [ -f "$file" ] && json_has_dgate_hooks "$file" "$mode"; then
    log "==> ${file} already configured; no changes needed"
    return 0
  fi
  tmp="$(mktemp)"
  if [ "$HAS_PYTHON3" -eq 1 ]; then
    if ! MERGE_MODE="$mode" python3 - "$file" "$tmp" <<'PYEOF'; then
import json, os, sys

src, dst, mode = sys.argv[1], sys.argv[2], os.environ["MERGE_MODE"]
try:
    with open(src) as f:
        data = json.load(f)
except FileNotFoundError:
    data = {}

def has_command(entries, command):
    return any(isinstance(e, dict) and e.get("command") == command for e in entries)

def fail(msg):
    print(msg, file=sys.stderr)
    sys.exit(1)

if mode == "antigravity":
    block = data.setdefault("dgate", {})
    if not isinstance(block, dict):
        fail(f'Refusing to merge: top-level "dgate" in {src} is not an object')
    for event in ("SessionStart", "Stop"):
        entries = block.setdefault(event, [])
        if not isinstance(entries, list):
            fail(f'Refusing to merge: "dgate.{event}" in {src} is not a list')
        if not has_command(entries, "dgate hook agy"):
            entries.append({"type": "command", "command": "dgate hook agy"})
else:  # claude / codex
    hooks = data.setdefault("hooks", {})
    if not isinstance(hooks, dict):
        fail(f'Refusing to merge: top-level "hooks" in {src} is not an object')
    for event, command in (("SessionStart", "dgate context"), ("Stop", "dgate")):
        entries = hooks.setdefault(event, [])
        if not isinstance(entries, list):
            fail(f'Refusing to merge: "hooks.{event}" in {src} is not a list')
        if any(isinstance(m, dict) and isinstance(m.get("hooks"), list)
               and has_command(m["hooks"], command) for m in entries):
            continue
        entries.append({"hooks": [{"type": "command", "command": command}]})

with open(dst, "w") as f:
    json.dump(data, f, indent=2)
    f.write("\n")
PYEOF
      rm -f "$tmp"
      err "Failed to merge dgate hooks into ${file}; leaving it untouched."
      return 1
    fi
  else
    # jq fallback
    local jq_in_cmd
    if [ -f "$file" ]; then
      jq_in_cmd=(cat "$file")
    else
      jq_in_cmd=(printf '{}')
    fi
    if [ "$mode" = "antigravity" ]; then
      if ! "${jq_in_cmd[@]}" | jq '
        .dgate = (.dgate // {})
        | .dgate.SessionStart = ((.dgate.SessionStart // [])
            + (if ((.dgate.SessionStart // []) | map(select(.command? == "dgate hook agy")) | length) == 0
               then [{"type": "command", "command": "dgate hook agy"}] else [] end))
        | .dgate.Stop = ((.dgate.Stop // [])
            + (if ((.dgate.Stop // []) | map(select(.command? == "dgate hook agy")) | length) == 0
               then [{"type": "command", "command": "dgate hook agy"}] else [] end))
      ' >"$tmp" 2>/dev/null; then
        rm -f "$tmp"
        err "Failed to merge dgate hooks into ${file} (jq); leaving it untouched."
        return 1
      fi
    else
      if ! "${jq_in_cmd[@]}" | jq '
        .hooks = (.hooks // {})
        | .hooks.SessionStart = ((.hooks.SessionStart // [])
            + (if ((.hooks.SessionStart // []) | map(.hooks? // [] | map(select(.command? == "dgate context")) | length) | add // 0) == 0
               then [{"hooks": [{"type": "command", "command": "dgate context"}]}] else [] end))
        | .hooks.Stop = ((.hooks.Stop // [])
            + (if ((.hooks.Stop // []) | map(.hooks? // [] | map(select(.command? == "dgate")) | length) | add // 0) == 0
               then [{"hooks": [{"type": "command", "command": "dgate"}]}] else [] end))
      ' >"$tmp" 2>/dev/null; then
        rm -f "$tmp"
        err "Failed to merge dgate hooks into ${file} (jq); leaving it untouched."
        return 1
      fi
    fi
  fi
  if [ -f "$file" ]; then
    cp -p "$file" "${file}.bak"
    log "==> Backed up ${file} to ${file}.bak"
  fi
  mv "$tmp" "$file"
  log "==> Updated ${file}"
}

# ---------------------------------------------------------------------------
# Git pre-push hook installation
# ---------------------------------------------------------------------------
expand_tilde() {
  case "$1" in
    "~")     printf '%s' "$HOME" ;;
    "~/"*)   printf '%s/%s' "$HOME" "${1#~/}" ;;
    *)       printf '%s' "$1" ;;
  esac
}

install_git_hook() {
  local hooks_path hooks_dir hook_src
  hooks_path="$(git config --global --get core.hooksPath || true)"
  if [ -n "$hooks_path" ]; then
    hooks_dir="$(expand_tilde "$hooks_path")"
    log "==> Respecting existing core.hooksPath: ${hooks_path}"
  else
    hooks_dir="$HOME/.git-hooks"
    mkdir -p "$hooks_dir"
    git config --global core.hooksPath "$hooks_dir"
    log "==> Set git core.hooksPath to ${hooks_dir}"
  fi
  mkdir -p "$hooks_dir"
  if [ -f "${hooks_dir}/pre-push" ] && ! grep -q dgate "${hooks_dir}/pre-push" 2>/dev/null; then
    mv "${hooks_dir}/pre-push" "${hooks_dir}/pre-push.dgate-orig"
    log "==> Preserved existing pre-push as ${hooks_dir}/pre-push.dgate-orig"
  fi
  hook_src="$(cd "$(dirname "$0")" 2>/dev/null && pwd)/hooks/git-pre-push.sh"
  if [ ! -f "$hook_src" ]; then
    hook_src="$(cd "$(dirname "$0")" && pwd)/git-pre-push.sh"
  fi
  if [ -f "$hook_src" ]; then
    cp "$hook_src" "${hooks_dir}/pre-push"
  else
    # Intentionally inlined so `curl | bash` works without a repo checkout;
    # kept byte-for-byte in sync with hooks/git-pre-push.sh by TestPrePushInstallSync.
    cat >"${hooks_dir}/pre-push" <<'PREPUSH'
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
ZERO_SHA="0000000000000000000000000000000000000000"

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

check_ref_range() {
  local local_sha="$1"
  local remote_sha="$2"

  # Skip pure ref deletions (local_sha is all zeros).
  if [ "$local_sha" = "$ZERO_SHA" ]; then
    return 0
  fi

  if [ "$remote_sha" != "$ZERO_SHA" ]; then
    dgate --range "${remote_sha}..${local_sha}"
    return $?
  fi

  # Brand-new remote ref (remote_sha is all zeros): check every commit on
  # local_sha not yet reachable from any remote tracking ref.
  local first_commit
  first_commit="$(git rev-list --reverse "${local_sha}" --not --remotes 2>/dev/null | head -n 1 || true)"
  if [ -n "$first_commit" ]; then
    if git rev-parse --verify -q "${first_commit}^" >/dev/null 2>&1; then
      dgate --range "${first_commit}^..${local_sha}"
      return $?
    fi
    # Root-commit-only history: diff against Git's empty tree so all new commits are checked.
    local empty_tree
    empty_tree="$(git hash-object -t tree /dev/null 2>/dev/null || true)"
    if [ -n "$empty_tree" ]; then
      dgate --range "${empty_tree}..${local_sha}"
      return $?
    fi
  fi

  if git rev-parse --verify -q "${local_sha}~1" >/dev/null 2>&1; then
    dgate --range "${local_sha}~1..${local_sha}"
  else
    dgate
  fi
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
if [ -n "$STDIN_BUFFER" ]; then
  checked_any=0
  while read -r local_ref local_sha remote_ref remote_sha; do
    [ -n "${local_ref:-}" ] || continue
    [ -n "${local_sha:-}" ] && [ -n "${remote_sha:-}" ] || continue
    checked_any=1
    check_ref_range "$local_sha" "$remote_sha" || exit $?
  done < <(replay_stdin)
  if [ "$checked_any" -eq 1 ]; then
    exit 0
  fi
fi

if [ -n "$UPSTREAM" ]; then
  exec dgate --range "${UPSTREAM}..HEAD"
elif git rev-parse --verify -q HEAD~1 >/dev/null 2>&1; then
  exec dgate --range "HEAD~1..HEAD"
else
  exec dgate
fi
PREPUSH
  fi
  chmod 755 "${hooks_dir}/pre-push"
  log "==> Installed dgate pre-push hook to ${hooks_dir}/pre-push"
}

# ---------------------------------------------------------------------------
# Layer 2 secret + config.toml helpers
# ---------------------------------------------------------------------------
CONFIG_DIR="$HOME/.config/dgate"
CONFIG_FILE="${CONFIG_DIR}/config.toml"
ENV_FILE="${CONFIG_DIR}/.env"
ENV_KEY="DGATE_GEMINI_API_KEY"

env_escape() {
  # Escape a value for a double-quoted KEY="value" .env line.
  local s="$1"
  s="${s//\\/\\\\}"
  s="${s//\"/\\\"}"
  printf '%s' "$s"
}

env_file_has_key() {
  # env_file_has_key <file> -> 0 when the file defines ENV_KEY.
  [ -f "$1" ] || return 1
  grep -qE "^[[:space:]]*(export[[:space:]]+)?${ENV_KEY}[[:space:]]*=" "$1" 2>/dev/null
}

write_env_key() {
  # write_env_key <api-key> -> writes DGATE_GEMINI_API_KEY into ~/.config/dgate/.env
  # (mode 600), replacing any existing definition and preserving other lines.
  # The key never goes into config.toml.
  local key="$1"
  mkdir -p "$CONFIG_DIR"
  chmod 700 "$CONFIG_DIR"
  (
    umask 077
    local tmp
    tmp="$(mktemp)"
    if [ -f "$ENV_FILE" ]; then
      awk -v key="$ENV_KEY" \
          -v h1="# dgate Layer 2 secret file. Keep this file private (chmod 600)." \
          -v h2="# An exported ${ENV_KEY} in your shell or CI overrides this value." '
        $0 == h1 || $0 == h2 { next }
        $0 ~ "^[[:space:]]*(export[[:space:]]+)?" key "[[:space:]]*=" { next }
        { print }
      ' "$ENV_FILE" >"$tmp"
    fi
    {
      printf '# dgate Layer 2 secret file. Keep this file private (chmod 600).\n'
      printf '# An exported %s in your shell or CI overrides this value.\n' "$ENV_KEY"
      printf '%s="%s"\n' "$ENV_KEY" "$(env_escape "$key")"
      [ -s "$tmp" ] && cat "$tmp"
    } >"${tmp}.new"
    mv "${tmp}.new" "$ENV_FILE"
    rm -f "$tmp"
    chmod 600 "$ENV_FILE"
  )
  log "==> Saved API key to ${ENV_FILE}"
}

ensure_config_file() {
  # Create a default rules file when absent, and make it private. Never
  # overwrites an existing config.toml and never writes an api_key into it.
  mkdir -p "$CONFIG_DIR"
  chmod 700 "$CONFIG_DIR"
  if [ ! -f "$CONFIG_FILE" ]; then
    (
      umask 077
      {
        printf '# dgate rules file (~/.config/dgate/config.toml)\n'
        printf '# All options: https://github.com/%s/blob/main/examples/config.example.toml\n' "$REPO_SLUG"
        printf '# The Layer 2 API key does NOT belong here; put it in %s as\n' "$ENV_FILE"
        printf '#   %s=<your-google-ai-studio-key>\n' "$ENV_KEY"
        printf '# Disable any rule below (or a built-in rule) with `enabled = false`.\n\n'
        cat <<'DEFAULT_CONFIG'
bootstrap_prompt = """
Vibe-coding first: plain language, zero flattery—push back on flaws directly. Lead with impact, options (pros/cons), and your pick; keep code details in code unless asked.
Read relevant code first. For non-trivial choices, debate alternatives and failure modes (self-debate or peer agents when available) and share a brief plan before coding.
Keep solutions minimal and build with building blocks: reuse existing code, stdlib, or popular maintained libraries over large custom builds. Never hand-roll common infrastructure (JSON/TOML/YAML parsing, cryptography, SemVer, HTTP, CLI parsing) where a well-known library exists; if hand-rolling is truly required, state the constraint and mark it with @invariant. Never cut validation, error handling, security, or dedicated tests.
Mark deliberate workarounds with @invariant + repo docs. End with unchecked risks.
"""

[rules.unnecessary_over_engineering]
mode = "all"
instructions = "Does the GIT DIFF introduce obvious over-engineering or reinvent the wheel where existing helpers, stdlib/native features, or a popular maintained open-source library should be used?"
true_description = "Adds single-use abstractions, unused layers/hooks, or hand-rolled common infrastructure (JSON/TOML/YAML parsing or serialization, hashing/HMAC/PBKDF2/Base64 or other cryptography, SemVer parsing, HTTP protocol handling, CLI argument parsing, UUID generation) where existing helpers, stdlib/native features, or a popular maintained library should be used, without an @invariant in the diff documenting a concrete constraint that forbids the library."
false_description = "Minimal direct code, necessary validation, error handling, security, dedicated tests, needed modularity, use of existing helpers/stdlib/popular maintained libraries, or hand-rolled code whose diff carries an @invariant documenting a concrete constraint (for example supply-chain audit, offline build, or single-file distribution) that forbids using a library."
hint = "Build with building blocks: replace hand-rolled common infrastructure with existing helpers, stdlib/native features, or a popular maintained library, or document the forbidding constraint with @invariant (never cut validation, error handling, or security)."

# Optional: uncomment to guard against brittle mocks replacing real E2E tests.
#[rules.prefer_real_e2e_over_mocks]
#mode = "all"
#instructions = "Does the GIT DIFF replace or bypass real end-to-end verification with brittle mocks or stubs?"
#true_description = "Tests mock out core integration paths instead of exercising real end-to-end behavior."
#false_description = "Tests exercise real end-to-end flows or only mock unavoidable external network boundaries."
#hint = "Prefer real end-to-end verification over brittle mocks for core integration paths."
DEFAULT_CONFIG
      } >"$CONFIG_FILE"
    )
    log "==> Created rules file: ${CONFIG_FILE}"
  fi
  chmod 600 "$CONFIG_FILE"
}

migrate_config_api_key() {
  # Older installers wrote api_key into config.toml. Move it to .env so
  # existing users keep working, then strip it from config.toml.
  local lineno key
  [ -f "$CONFIG_FILE" ] || return 0
  lineno="$(awk '/^[[:space:]]*\[.*\]/ { intable = 1 }
                !intable && /^[[:space:]]*api_key[[:space:]]*=/ { print NR; exit }' "$CONFIG_FILE")"
  [ -n "$lineno" ] || return 0
  key="$(awk -v n="$lineno" '
    NR == n {
      sub(/^[^=]*=[[:space:]]*/, "")
      if (substr($0, 1, 1) == "\"") {
        sub(/^"/, "")
        sub(/".*$/, "")
      } else if (substr($0, 1, 1) == "'"'"'") {
        sub(/^'"'"'/, "")
        sub(/'"'"'.*$/, "")
      } else {
        sub(/[[:space:]]*#.*$/, "")
        sub(/[[:space:]]+$/, "")
      }
      print
      exit
    }
  ' "$CONFIG_FILE")"
  cp -p "$CONFIG_FILE" "${CONFIG_FILE}.bak"
  log "==> Backed up rules file to ${CONFIG_FILE}.bak"
  if [ -n "$key" ] && ! env_file_has_key "$ENV_FILE"; then
    write_env_key "$key"
  fi
  (
    umask 077
    local tmp
    tmp="$(mktemp)"
    sed "${lineno}d" "$CONFIG_FILE" >"$tmp"
    mv "$tmp" "$CONFIG_FILE"
    chmod 600 "$CONFIG_FILE"
  )
  log "==> Removed api_key from ${CONFIG_FILE} (secrets live in ${ENV_FILE})"
}

write_probe_config() {
  # write_probe_config <api-key> -> writes a disposable probe config.toml and
  # sibling .env into $DOWNLOAD_DIR/probe-cfg with 0600 permissions before
  # writing the key (never touches the user's real rules or secret files).
  local probe_dir="${DOWNLOAD_DIR}/probe-cfg"
  local probe_cfg="${probe_dir}/config.toml"
  local probe_env="${probe_dir}/.env"
  (
    umask 077
    mkdir -p "$probe_dir"
    chmod 700 "$probe_dir"
    : >"$probe_cfg"
    chmod 600 "$probe_cfg"
    printf '%s="%s"\n' "$ENV_KEY" "$(env_escape "$1")" >"$probe_env"
    chmod 600 "$probe_env"
  )
}

run_layer2_probe() {
  # run_layer2_probe <config-file> -> runs the installed dgate binary against
  # a disposable probe repo; never touches the user's real dgate state.
  # Clears DGATE_GEMINI_API_KEY in the child environment so dgate verifies the
  # key stored in the .env sibling next to <config-file>.
  # Exit codes: 0 (probe passed, API returned a valid decision),
  #             2 (probe ran and triggered a VERIFY decision - still a valid
  #                API response, so the key works),
  #             1 (missing/invalid key, network error, or other failure).
  local cfg="$1" probe_repo="$DOWNLOAD_DIR/probe/repo" rc=1
  if ! command -v git >/dev/null 2>&1; then
    log "==> Skipping Layer 2 live check (git is not installed)"
    return 3
  fi
  rm -rf "${DOWNLOAD_DIR}/probe"
  mkdir -p "$probe_repo"
  (
    cd "$probe_repo"
    git init -q .
    git config user.email "probe@dgate.invalid"
    git config user.name "dgate probe"
    printf '# Probe\nDefault port is 8080.\n' >README.md
    mkdir -p src
    printf 'package main\n\nconst port = 8080\n' >src/main.go
    git add .
    git commit -qm "probe base"
    printf 'package main\n\nconst port = 8080 // unchanged\n' >src/main.go
  ) || return 1
  set +e
  DGATE_GEMINI_API_KEY="" XDG_STATE_HOME="$DOWNLOAD_DIR/state" "${INSTALL_DIR}/dgate" \
    --strict-api --force --timeout 10 --config "$cfg" --repo "$probe_repo" \
    >"$DOWNLOAD_DIR/probe_stdout" 2>"$DOWNLOAD_DIR/probe_stderr"
  rc=$?
  set -e
  return "$rc"
}

layer2_check_enabled() {
  case "${DGATE_SKIP_LAYER2_CHECK:-}" in
    1|y|Y) return 1 ;;
    *)     return 0 ;;
  esac
}

report_probe_error() {
  # report_probe_error -> prints a concise stderr snippet (never the API key).
  local snippet
  snippet="$(grep -m1 -E 'api error|skipped|error:' "$DOWNLOAD_DIR/probe_stderr" 2>/dev/null || true)"
  if [ -z "$snippet" ]; then
    snippet="$(tail -n 1 "$DOWNLOAD_DIR/probe_stderr" 2>/dev/null || true)"
  fi
  snippet="$(printf '%s' "$snippet" | tr -d '\r' | cut -c1-240)"
  [ -n "$snippet" ] && err "    ${snippet}"
}

# ---------------------------------------------------------------------------
# Tool detection and prompts
# ---------------------------------------------------------------------------
AGY_DETECTED=0
[ -d "$HOME/.gemini" ] && AGY_DETECTED=1
[ "$AGY_DETECTED" -eq 0 ] && command -v agy >/dev/null 2>&1 && AGY_DETECTED=1

CLAUDE_DETECTED=0
[ -d "$HOME/.claude" ] && CLAUDE_DETECTED=1
[ "$CLAUDE_DETECTED" -eq 0 ] && command -v claude >/dev/null 2>&1 && CLAUDE_DETECTED=1

CODEX_HOME_DIR="${CODEX_HOME:-$HOME/.codex}"
CODEX_DETECTED=0
[ -d "$CODEX_HOME_DIR" ] && CODEX_DETECTED=1
[ "$CODEX_DETECTED" -eq 0 ] && command -v codex >/dev/null 2>&1 && CODEX_DETECTED=1

GIT_DETECTED=0
command -v git >/dev/null 2>&1 && GIT_DETECTED=1

log ""
log "==> Detected tools:"
[ "$AGY_DETECTED" -eq 1 ]   && log "    - Antigravity (~/.gemini)"
[ "$CLAUDE_DETECTED" -eq 1 ] && log "    - Claude Code (~/.claude)"
[ "$CODEX_DETECTED" -eq 1 ] && log "    - Codex CLI (${CODEX_HOME_DIR})"
[ "$GIT_DETECTED" -eq 1 ]   && log "    - Git"
if [ $((AGY_DETECTED + CLAUDE_DETECTED + CODEX_DETECTED + GIT_DETECTED)) -eq 0 ]; then
  log "    (none of Antigravity / Claude Code / Codex CLI / Git detected)"
fi

log ""
if [ "${DGATE_NONINTERACTIVE:-}" = "y" ] || [ "${DGATE_NONINTERACTIVE:-}" = "Y" ] \
   || [ "${DGATE_NONINTERACTIVE:-}" = "1" ]; then
  log "==> DGATE_NONINTERACTIVE is set: using safe defaults for every prompt"
fi

if [ "$AGY_DETECTED" -eq 1 ]; then
  if [ "$(yes_no "${DGATE_INSTALL_AGY:-}" "Install the Antigravity hook? [y/N] ")" = "y" ]; then
    mkdir -p "$HOME/.gemini/config"
    merge_json_hooks "$HOME/.gemini/config/hooks.json" antigravity || true
  else
    log "==> Skipped Antigravity hook"
  fi
fi

if [ "$CLAUDE_DETECTED" -eq 1 ]; then
  if [ "$(yes_no "${DGATE_INSTALL_CLAUDE:-}" "Install the Claude Code hook? [y/N] ")" = "y" ]; then
    mkdir -p "$HOME/.claude"
    merge_json_hooks "$HOME/.claude/settings.json" claude || true
  else
    log "==> Skipped Claude Code hook"
  fi
fi

if [ "$CODEX_DETECTED" -eq 1 ]; then
  if [ "$(yes_no "${DGATE_INSTALL_CODEX:-}" "Install the Codex CLI hook? [y/N] ")" = "y" ]; then
    mkdir -p "$CODEX_HOME_DIR"
    merge_json_hooks "${CODEX_HOME_DIR}/hooks.json" codex || true
    log "==> Note: inside a Codex session you may need to run /hooks to trust the"
    log "    new hook, and set [features] codex_hooks = true in"
    log "    ${CODEX_HOME_DIR}/config.toml if hook support is disabled."
  else
    log "==> Skipped Codex CLI hook"
  fi
fi

if [ "$GIT_DETECTED" -eq 1 ]; then
  if [ "$(yes_no "${DGATE_INSTALL_GIT:-}" "Install the global Git pre-push hook? [y/N] ")" = "y" ]; then
    install_git_hook || true
  else
    log "==> Skipped Git pre-push hook"
  fi
fi

# Move any api_key an older installer left in config.toml into .env.
migrate_config_api_key

LAYER2_ANSWERED=0
LAYER2_PROMPT_ENABLED=0
if [ -n "${DGATE_GEMINI_API_KEY:-}" ] \
   || [ "$(yes_no "${DGATE_ENABLE_LAYER2:-}" "Enable Layer 2 doc & workaround reminders? (needs a free Google AI Studio API key) [y/N] ")" = "y" ]; then
  LAYER2_PROMPT_ENABLED=1
fi

probe_verified_key() {
  # probe_verified_key <key> -> runs the live probe against a temporary
  # probe-cfg/config.toml + .env (NOT the real rules or secret files).
  # Returns 0 on success, 1 on failure.
  write_probe_config "$1"
  rc=0
  run_layer2_probe "${DOWNLOAD_DIR}/probe-cfg/config.toml" || rc=$?
  case "$rc" in
    0|2) return 0 ;;  # 0 = pass, 2 = VERIFY decision (key works)
    3)   return 0 ;;  # probe unavailable (no git); accept unverified
    *)   return 1 ;;
  esac
}

if [ "$LAYER2_PROMPT_ENABLED" -eq 1 ]; then
  if [ -n "${DGATE_GEMINI_API_KEY:-}" ]; then
    # Non-interactive path: key came from the environment.
    API_KEY="$DGATE_GEMINI_API_KEY"
    LAYER2_ANSWERED=1
    ensure_config_file
    write_env_key "$API_KEY"
    if layer2_check_enabled; then
      rc=0
      run_layer2_probe "$CONFIG_FILE" || rc=$?
      case "$rc" in
        0|2) log "==> Layer 2 live check: OK (API key verified)" ;;
        3)   : ;;
        *)
          log ""
          err "Warning: Layer 2 live check failed - verify your API key or network; dgate will still work in Layer 1 local-only mode"
          report_probe_error
          ;;
      esac
    fi
  else
    # Interactive path: verify the key BEFORE writing it to the rules file.
    API_KEY=""
    if [ -n "$TTY_FD" ]; then
      attempts=0
      while [ "$attempts" -lt 3 ]; do
        if [ "$attempts" -eq 0 ]; then
          API_KEY="$(ask_secret "Enter your Google AI Studio API key (input hidden, Enter to skip): ")"
        else
          API_KEY="$(ask_secret "Key check failed. Re-enter API key (or press Enter to save Layer 1 local-only / keep existing rules): ")"
        fi
        printf '\n' >&2
        if [ -z "$API_KEY" ]; then
          API_KEY=""
          break
        fi
        if layer2_check_enabled && ! probe_verified_key "$API_KEY"; then
          log ""
          err "Warning: Layer 2 live check failed - verify your API key or network; dgate will still work in Layer 1 local-only mode"
          report_probe_error
          attempts=$((attempts + 1))
          if [ "$attempts" -lt 3 ]; then
            API_KEY=""
            continue
          fi
          API_KEY=""
        else
          if layer2_check_enabled; then
            log "==> Layer 2 live check: OK (API key verified)"
          fi
          LAYER2_ANSWERED=1
          ensure_config_file
          write_env_key "$API_KEY"
          break
        fi
      done
    else
      # No TTY at all: nothing to prompt for; keep Layer 1 only.
      API_KEY=""
    fi
    if [ "$LAYER2_ANSWERED" -eq 0 ]; then
      # Key never verified: do not write it; fall back to Layer 1 keeping
      # any existing rules file and secret file untouched.
      ensure_config_file
    fi
  fi
else
  # Layer 2 not enabled now: still re-check an existing key on re-runs.
  ensure_config_file
  if layer2_check_enabled && env_file_has_key "$ENV_FILE"; then
    rc=0
    run_layer2_probe "$CONFIG_FILE" || rc=$?
    case "$rc" in
      0|2) log "==> Layer 2 live check: OK (existing API key verified)" ;;
      3)   : ;;
      *)
        log ""
        err "Warning: Layer 2 live check failed - verify your API key or network; dgate will still work in Layer 1 local-only mode"
        report_probe_error
        if [ -n "$TTY_FD" ] && [ "${DGATE_NONINTERACTIVE:-}" != "y" ] \
           && [ "${DGATE_NONINTERACTIVE:-}" != "Y" ] && [ "${DGATE_NONINTERACTIVE:-}" != "1" ]; then
          attempts=0
          REPLACEMENT_DONE=0
          while [ "$attempts" -lt 3 ] && [ "$REPLACEMENT_DONE" -eq 0 ]; do
            API_KEY="$(ask_secret "Key check failed. Re-enter API key (or press Enter to keep existing secret file): ")"
            printf '\n' >&2
            if [ -z "$API_KEY" ]; then
              break
            fi
            if probe_verified_key "$API_KEY"; then
              log "==> Layer 2 live check: OK (API key verified)"
              write_env_key "$API_KEY"
              REPLACEMENT_DONE=1
            else
              log ""
              err "Warning: Layer 2 live check failed - verify your API key or network; dgate will still work in Layer 1 local-only mode"
              report_probe_error
              attempts=$((attempts + 1))
            fi
          done
          if [ "$REPLACEMENT_DONE" -eq 0 ]; then
            log "==> Kept existing secret file unchanged"
          fi
        fi
        ;;
    esac
  fi
fi

log ""
log "==> Installation complete!"
log ""
log "    Next steps:"
log "      dgate --dry-run           Preview what would be checked (offline)"
log "      dgate                     Check the current repository"
log "      dgate log                 Show recent check results"
log "      dgate log --dismissed     Review why reminders were dismissed"
log ""
log "    Docs: https://github.com/${REPO_SLUG}#readme"
