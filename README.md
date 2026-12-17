# dgate

**English** | [简体中文](README.zh-CN.md)

A cross-agent **local deterministic hard lock + background silent memory guard** CLI for code changes (pure Go with a single zero-transitive-dependency TOML parser, cross-compilable into a `CGO_ENABLED=0` static single binary for macOS / Linux / Windows).

Hook it into Claude Code, Antigravity (`agy`), Codex CLI, Omnigent, or Git `pre-push` to enforce personal coding invariants locally in **0 ms** and run lightweight background doc/workaround reminders silently between `dgate` and the main AI—without maintaining `AGENTS.md` in every repo and without interrupting humans with technical review popups.

## Two-Layer Silent Architecture

### Layer 1: Local Deterministic Hard Engine (0 ms, 0 API, exact `file:line`)
Runs first on every diff and hard-blocks (exit `2`) with exact `file:line` locations and source snippets—never auto-bypassed by `--max-retries`:

- **`non_english_code_or_comments`**: flags non-English comments or identifiers in added source lines (skips Markdown/docs, i18n paths, and localized UI string literals; disable via `[rules.non_english_code_or_comments] enabled = false`).
- **`inline_unit_tests`**: blocks inline unit test blocks inside production source files (e.g., Rust `#[cfg(test)]` / `mod tests`, Go `func Test...(*testing.T)` outside `*_test.go`, Python/JS inline tests; disable via `[rules.inline_unit_tests] enabled = false`).
- **`@invariant` anti-tampering hard lock**: protects real-world non-standard implementations marked with `@invariant` comments. Modifying or deleting an `@invariant` comment line **or** editing inside its adjacent protected code block immediately blocks the AI from "cleaning it up" back into textbook patterns (only unlockable via `dgate --dismiss <diff_hash> --reason "..."` when the user explicitly requests lifting the constraint).
- **Privacy isolation (`local_only_paths`)**: repositories matching `local_only_paths` in `~/.config/dgate/config.toml` (supports `~`, directory prefixes, `/**`, and globs) run Layer 1 only and **never** send diffs to any external API.

### Layer 2: Background Lightweight Semantic Layer (`gemini-decision-2`)
Only runs when the repo is not in `local_only_paths` **and** at least one semantic rule is active (repos with no docs and no custom rules skip the cloud API completely in 0 ms):

- **Focused rule set** (`with_docs` by default): `doc_or_spec_contradiction`, `doc_drift_needs_update`, `undocumented_workaround_or_deviation` (ensuring new non-standard workarounds add an inline `@invariant` comment + doc entry), plus any custom `[rules.<name>]` in `config.toml`.
- **Silent `VERIFY` loop (no user popups)**: instead of blind hard-blocking or showing `1/2/3` menus to humans, semantic hits (`>= threshold`, default `0.75`) emit a restrained `[dgate] VERIFY` prompt to the main AI stating that `dgate` cannot see conversation history—the AI silently fixes real omissions, or silently runs `dgate --dismiss <diff_hash> --reason "<brief reason>"` when a change was explicitly requested or is a false positive.
- **Zero output tokens & free-tier friendly**: ~120–800 ms via Google AI Studio Decisions API (`37,500` default input token budget, 0 output tokens), with `.git/.dgate_cache.json` deduplication, Layer 2 `--max-retries` anti-loop, stack-specific lint reminders, and a non-intrusive XDG JSONL audit log (`dgate log`).

### Repository & Folder-Level Rules
- **Global zero-intrusion `[[scopes]]`** (`~/.config/dgate/config.toml`): customize `local_only`, `lint_reminder`, `threshold`, and rule overrides per repository path (`~`, directory prefixes, `/**`, globs, symlinked directories) without adding any file to target repositories.
- **Safe-whitelist `<repo>/.dgate/project.toml` + `[[paths]]`**: optional single project file supporting repository-wide `[rules.*]`, `lint_reminder`, and folder/file-level `[[paths]]` (`dir/**`, `**/*.ext`, `dir/*`, `*.ext`). `ignore = true` skips `non_english_code_or_comments` and `inline_unit_tests` while keeping `@invariant` protection active by default. Security-sensitive global keys (`api_key`, `endpoint`, `model`, `local_only*`, `log_*`, `userinfo`, `threshold`, etc.) are strictly ignored; set `allow_project_config = false` (or `DGATE_ALLOW_PROJECT_CONFIG=0`) to disable project configs globally.

### Non-Intrusive Global Audit Log (`dgate log`)
- Appends metadata-only JSONL events to `$XDG_STATE_HOME/dgate/events.jsonl` (default `~/.local/state/dgate/events.jsonl`; `0700` dir, `0600` file, auto-rotates to `.1` at `5 MiB`, never writes inside repositories, never logs source snippets or API keys, silently ignores I/O failures).
- Inspect history anytime with `dgate log` (`--limit`, `--dismissed`, `--repo <path|.>`, `--status`, `--json`).

See [`docs/DESIGN.md`](docs/DESIGN.md) (plus [`docs/PAIN_POINTS.md`](docs/PAIN_POINTS.md) and [`docs/SCOPE_REDUCTION.md`](docs/SCOPE_REDUCTION.md)) for the full design rationale.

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

# Preview local checks, sniffing mode, active rules, and estimated tokens (no API call)
dgate --dry-run

# Check a specific commit range (suitable for pre-push / PR)
dgate --range main..HEAD

# Silently dismiss a verified false positive or user-authorized exception (caches 0ms pass)
dgate --dismiss current --reason "user explicitly requested this behavior"

# Inspect global audit log (or review AI self-dismissal reasons)
dgate log --limit 20
dgate log --dismissed --repo .

# Output JSON results / adjust threshold
dgate --json --threshold 0.80
```

## Global Hook Integration

The `hooks/` and `examples/` directories ship ready-to-use templates:

- `hooks/claude-settings.json`: merge into `~/.claude/settings.json` (Claude Code `SessionStart` + `Stop` hooks)
- `hooks/antigravity-hooks.json`: merge into `~/.gemini/config/hooks.json` (Antigravity `SessionStart` + `Stop` hooks via native `dgate hook agy`, speaking strict protojson with exit `0`)
- `hooks/omnigent-policy.yaml`: plug into the Omnigent global verification gate
- `hooks/git-pre-push.sh`: configure as a global Git `pre-push` hook
- `examples/config.example.toml`: copy to `~/.config/dgate/config.toml` for unified settings (`local_only_paths`, `[[scopes]]`, `log_*`, `allow_project_config`, `api_key`, Layer 1/Layer 2 rule toggles, custom rules, and `userinfo` injected via `dgate context` with a **512 non-whitespace character** hard limit)
- `examples/project.example.toml`: copy to `<repo>/.dgate/project.toml` for optional repository-wide and folder-level (`[[paths]]`) whitelisted rules

## Configuration (`~/.config/dgate/config.toml`)

All global settings live in a single optional TOML file at `~/.config/dgate/config.toml` (override via `--config` or `DGATE_CONFIG_FILE`):

```toml
# Optional settings (built-in defaults shown, commented out):
#model = "gemini-decision-2"
#threshold = 0.75
#max_tokens = 37500
#max_retries = 2
#timeout = 15.0
#lint_reminder = true

# API key (GEMINI_API_KEY env var takes precedence; chmod 600 recommended):
#api_key = ""

# Privacy isolation: repos matching these paths run Layer 1 only (0 external API calls):
local_only_paths = ["~/work/private", "~/clients/**"]

# User profile injected via `dgate context` (<= 512 non-whitespace chars):
userinfo = "I am a vibe-coding user. Report conclusions in plain language."

# Disable a Layer 1 local rule if desired:
#[rules.inline_unit_tests]
#enabled = false

# Add a custom Layer 2 semantic rule:
[rules.prefer_real_e2e_over_mocks]
mode = "all"
instructions = "Does the GIT DIFF replace real end-to-end verification with brittle mocks?"
```

Precedence is strictly: **CLI flag > environment variable > config.toml > built-in default**.

## Environment Variables

| Variable | Default | Description |
| --- | --- | --- |
| `GEMINI_API_KEY` | none | Google AI Studio API key (takes precedence over `api_key` in `config.toml`; fails open unless `--strict-api`) |
| `DGATE_MODEL` | `gemini-decision-2` | Model name |
| `DGATE_THRESHOLD` | `0.75` | Layer 2 `VERIFY` threshold `[0, 1]` |
| `DGATE_MAX_TOKENS` | `37500` | Estimated input token limit per request |
| `DGATE_MAX_RETRIES` | `2` | Maximum consecutive Layer 2 `VERIFY` prompts on the same diff (does not bypass Layer 1) |
| `DGATE_TIMEOUT` | `15.0` | HTTP timeout in seconds |
| `DGATE_LINT_REMINDER` | `1` | Set to `0` to disable stack-specific lint reminders |
| `DGATE_ALLOW_PROJECT_CONFIG` | `1` | Set to `0` to ignore `<repo>/.dgate/project.toml` globally |
| `DGATE_LOG_FILE` | `$XDG_STATE_HOME/dgate/events.jsonl` | Path to the global JSONL audit log (fallback `~/.local/state/dgate/events.jsonl`) |
| `DGATE_LOG_ENABLED` | `1` | Set to `0` to disable global audit logging |
| `DGATE_CONFIG_FILE` | `~/.config/dgate/config.toml` | Path to the unified TOML config file |
| `DGATE_SKIP` | empty | Set to `1` to skip the check temporarily |

## Running Tests

```bash
go test -v ./...
```
