# dgate

**English** | [简体中文](README.zh-CN.md)

A zero-configuration semantic gate CLI for code changes, powered by Google AI Studio **`gemini-decision-2`** (pure Go with a single zero-transitive-dependency TOML parser, cross-compilable into a `CGO_ENABLED=0` static single binary for macOS / Linux / Windows).

Hook it into Claude Code, Antigravity (`agy`), Codex CLI, Omnigent, or Git `pre-push` to intercept high-confidence risks before an Agent finishes its turn or code gets pushed — with a single ~120ms–800ms Decisions API call that consumes 0 output tokens. No need to maintain an `AGENTS.md` in every repository, and no extra read-only reviewer accounts to configure.

## Core Design

- **Automatic with-docs / no-docs switching**: Automatically sniffs out documentation in the repository (`docs/`, `spec/`, `kb/`, `README.md`, etc.) along with accompanying tests/scripts. When documentation exists, it additionally checks whether the implementation violates documented constraints and whether the documentation missed an update; when there is none, it degrades gracefully instead of fabricating documentation issues.
- **Built-in personal engineering preferences + global rule extension**:
  - Built-in `inline_or_low_value_tests` rule by default: favors meaningful E2E tests and blocks unit tests inlined into business source files (such as inline `#[cfg(test)]` blocks) as well as meaningless boilerplate/empty-shell unit tests; genuinely necessary unit tests should live in dedicated test files.
  - Built-in `non_english_code_or_comments` rule by default: requires that code identifiers, comments, and docstrings in source files be written in English (user-facing localized documentation and i18n copy are unaffected).
  - Built-in `undocumented_workaround_or_deviation` rule by default: when a special environment requires deliberately deviating from conventional best practices, it demands both an in-source English comment explaining the reason and a corresponding note captured in the repository documentation; once fully recorded, subsequent audits automatically recognize it as a confirmed constraint, avoiding repeated false positives.
  - Cross-repository personal preferences are configured in a single `~/.config/dgate/config.toml` file (override its path via `--config` / `DGATE_CONFIG_FILE`) — add custom rules under `[rules.<name>]` or disable a built-in one with `enabled = false`; see `examples/config.example.toml`.
- **Three-tier silent/negotiated gating (no nitpicking; ask the user when uncertain)**:
  - `< 0.45`: silently allow (exit `0`).
  - `0.45 ~ 0.75` (gray zone): exit `2` and print `[dgate] NEEDS_USER_DECISION` (`"status": "ask_user"` with `--json`), instructing the Agent to first present interactive options to the user (fix / run `dgate --allow <diff_hash>` to allow it this time / adjust global rules), and each diff is asked about at most once.
  - `>= 0.75`: high-confidence risk (`BLOCKED`, exit `2`), for the Agent to review and fix directly.
- See [`docs/DESIGN.md`](docs/DESIGN.md) for the full architecture and design trade-offs.
- **Automatic lint reminders**: When source code changes are detected, it automatically reminds you to run the appropriate static analysis tool for the language stack (e.g. `cargo clippy`, `golangci-lint`/`go vet`, `ruff check`, `npm run lint`, `clang-tidy`, `shellcheck`) at zero extra token cost; documentation-only changes are left alone, and it can be turned off with `DGATE_LINT_REMINDER=0`.
- **Anti-infinite-loop + cache deduplication**: Results are cached in `.git/.dgate_cache.json` (keeping the working tree clean). A diff that already passed is allowed through instantly in 0ms; after the same diff is blocked `--max-retries` consecutive times (default `2`), it is automatically allowed through to prevent looping; `DGATE_SKIP=1` skips a check temporarily.
- **Free-tier friendly**: Default input budget of `37,500` tokens (75% of the Google AI Studio free-tier `50,000 TPM`), with 0 output tokens per request.

## Installation & Build

```bash
export GEMINI_API_KEY="your-google-ai-studio-key"

# Install to $GOBIN / $GOPATH/bin (dgate available globally)
go install ./cmd/dgate
# Or use the Makefile to install / build the binary for the current platform
make install
make build

# Cross-compile single binaries for all platforms (output to dist/, supports macOS/Linux/Windows)
make cross
```

## Common Commands

```bash
# Check the current repository's working-tree changes (default)
dgate

# Preview only the sniffing results, mode, and estimated tokens (no API call, no key required)
dgate --dry-run

# Check a specific commit range (suitable for pre-push / PR)
dgate --range main..HEAD

# Output JSON results / adjust thresholds
dgate --json --threshold 0.80
```

## Global Hook Integration

The `hooks/` and `examples/` directories ship ready-to-use configurations and example templates:

- `hooks/claude-settings.json`: merge into `~/.claude/settings.json` (Claude Code `Stop` hook)
- `hooks/antigravity-hooks.json`: merge into `~/.gemini/config/hooks.json` (Antigravity `SessionStart` + `Stop` hooks via the native `dgate hook agy` subcommand; Antigravity pipes hook JSON on stdin and requires strict protojson on stdout with exit `0`)
- `hooks/omnigent-policy.yaml`: plug into the Omnigent global verification gate
- `hooks/git-pre-push.sh`: configure as a global Git `pre-push` hook
- `examples/config.example.toml`: copy to `~/.config/dgate/config.toml` to customize cross-repository preference rules, optional top-level settings, and your user profile / communication style (automatically injected via `dgate context` on `SessionStart`, **hard limit of 512 non-whitespace characters** on `userinfo` — exceeding it exits `2` and blocks)

## Configuration (`~/.config/dgate/config.toml`)

All global settings live in a single optional TOML file at `~/.config/dgate/config.toml` (override via `--config` or `DGATE_CONFIG_FILE`). Every top-level key is optional:

```toml
# Optional settings (built-in defaults shown, commented out):
#model = "gemini-decision-2"
#threshold = 0.75
#ask_threshold = 0.45
#max_tokens = 37500
#max_retries = 2
#timeout = 15.0
#lint_reminder = true

# API key (the GEMINI_API_KEY env var takes precedence over this value):
#api_key = ""

# User profile injected via `dgate context` (<= 512 non-whitespace chars):
userinfo = "I am a vibe-coding user. Report conclusions in plain language."

[rules.my_custom_rule]
instructions = "Does the diff add debug prints?"

[rules.inline_or_low_value_tests]
enabled = false
```

Precedence is strictly: **CLI flag > environment variable > config.toml > built-in default**. An explicit zero value in `config.toml` (e.g. `lint_reminder = false` or `max_retries = 0`) still overrides the default.

## Environment Variables

| Variable | Default | Description |
| --- | --- | --- |
| `GEMINI_API_KEY` | none | Google AI Studio API key (takes precedence over `api_key` in config.toml; when both are unset, fails open and skips by default; add `--strict-api` to block on failure instead) |
| `DGATE_MODEL` | `gemini-decision-2` | Model name |
| `DGATE_ASK_THRESHOLD` | `0.45` | Gray-zone threshold for asking the user `[0, 1]` (set to `>= DGATE_THRESHOLD` to disable) |
| `DGATE_THRESHOLD` | `0.75` | High-confidence direct-block threshold `[0, 1]` |
| `DGATE_MAX_TOKENS` | `37500` | Estimated input token limit per request |
| `DGATE_MAX_RETRIES` | `2` | Maximum consecutive blocks for the same diff |
| `DGATE_TIMEOUT` | `15.0` | HTTP timeout in seconds (matches `timeout` in config.toml) |
| `DGATE_CONFIG_FILE` | `~/.config/dgate/config.toml` | Path to the unified TOML config file |
| `DGATE_SKIP` | empty | Set to `1` to skip the check temporarily |

## Running Tests

```bash
go test -v ./...
```
