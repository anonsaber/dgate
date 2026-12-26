# dgate Design Document

> For the critical pain-point analysis and scope-reduction rationale behind this architecture, see [`PAIN_POINTS.md`](PAIN_POINTS.md) and [`SCOPE_REDUCTION.md`](SCOPE_REDUCTION.md). For a practical guide to `bootstrap_prompt`, writing Layer 2 rules, and precedence, see [`PROMPTS_AND_RULES.md`](PROMPTS_AND_RULES.md) ([简体中文](PROMPTS_AND_RULES.zh-CN.md)).

## 1. Positioning & Core Principle

`dgate` is a cross-agent **local deterministic hard lock + background silent memory guard** (*Deterministic First, Semantic Last, Silent Loop*).

Rather than acting as an all-purpose lightweight code reviewer (where a context-blind classifier tries to guess logic bugs or API breaks and interrupts humans with gray-zone menus), `dgate` focuses strictly on three durable gaps that persist even as frontier models grow stronger:
1. **Soft prompt drift in long sessions**: personal engineering rules written in `AGENTS.md` / `CLAUDE.md` fade after 20–30 turns or context compaction.
2. **Real-world non-standard implementations (`@invariant`)**: environment-constrained workarounds get silently "cleaned up" back into textbook patterns by later sessions.
3. **Cross-agent single-point config & silent execution**: one `~/.config/dgate/config.toml` works across Claude Code, Antigravity, Codex CLI, Omnigent, and Git `pre-push`, resolving AI discipline issues silently in the background (`gate <-> main AI`) without interrupting the user.

## 2. Architecture

### 2.1 Standalone Go Binary with a Single TOML Dependency
`dgate` is written in pure Go (standard library: `net/http`, `encoding/json`, `os/exec`, `crypto/sha256`, `flag`, `regexp`, `unicode`) plus a single zero-transitive-dependency TOML parser (`github.com/BurntSushi/toml`) for the unified `~/.config/dgate/config.toml`. It compiles to a ~5–6 MB static single binary (`CGO_ENABLED=0`, `make cross`) for macOS, Linux, and Windows with <5 ms cold startup.

### 2.2 Layer 1: Local Deterministic Hard Engine (`internal/dgate/local.go`)
Layer 1 runs first in **0 ms with 0 API calls**, parsing exact unified diff hunk line numbers (including untracked new text files) and skipping lockfiles, build directories, and binary noise. Any hit exits `2` (`status: "blocked"`) with exact `file:line` locations and source snippets—and is **never** auto-bypassed by `--max-retries`:

1. **`non_english_code_or_comments`** (default enabled; disable via `[rules.non_english_code_or_comments] enabled = false`):
   - Scans added lines in source files for non-ASCII letters (`unicode.IsLetter(r) && r > 0x7F`) in comments or code identifiers (stripping quoted string literals so localized UI copy does not false-positive).
   - Skips Markdown/docs and common i18n/locale directories (`i18n/`, `l10n/`, `locale/`, `locales/`, `translations/`, `lang/`, `messages/`).
   - English-only by default. `[rules.non_english_code_or_comments] comment_languages = ["cjk"]` additionally allows Han, Hiragana, Katakana (including halfwidth katakana and the prolonged sound mark `ー`), and Hangul letters in comments and identifiers (`han`/`zh`, `ja` for Kanji+kana, `hiragana`, `katakana`, `hangul`/`ko` select subsets). `punctuation_widths` defaults to `["fullwidth", "halfwidth"]`; narrowing it makes the other width block in comments with a tailored hint. Both options also work in `[[scopes]]` and `.dgate/project.toml` `[[paths]]` rules (and can be reset with `[]`).
2. **`inline_unit_tests`** (default enabled; disable via `[rules.inline_unit_tests] enabled = false`):
   - Scans added lines in production source files for inline unit test blocks (e.g., Rust `#[cfg(test)]` / `mod tests`, Go `func Test...(*testing.T)` in non-`_test.go`, Python `unittest.TestCase` / `def test_...`, JS/TS `import.meta.vitest` or top-level `describe`/`test`/`it`).
   - Excludes dedicated test directories (`tests/`, `test/`, `__tests__/`, `spec/`, `specs/`) and test filenames (`*_test.*`, `test_*`, `*.test.*`, `*.spec.*`, `*Test.*`).
3. **`@invariant` Anti-Tampering Hard Lock (`invariant_protection`)**:
   - Directly blocks any diff that deletes or modifies a comment line containing `@invariant`.
   - Reads the base-revision file (`git show <baseRev>:<path>`) to compute the protected block span `[startLine, endLine]` immediately following every `@invariant` comment (matching brace blocks for C-like/Go/Rust/JS/TS/etc., indent blocks for Python/YAML, or contiguous statements), catching edits inside protected code even when the `@invariant` line itself sits outside the 3-line diff context.
   - Brand-new `@invariant` annotations added in the current diff pass cleanly.
   - Block feedback explicitly instructs the main AI never to refactor `@invariant`-protected code for "best practices / code cleanliness"; only if the user explicitly asked to lift or change the constraint may the AI run `dgate --dismiss current --reason "<brief reason>" --evidence user-requested`.
4. **Privacy Isolation (`local_only_paths`)**:
   - `local_only_paths` in `config.toml` accepts `~`, directory prefixes, `/**` recursive prefixes, and `filepath.Match` globs.
   - Matching repositories run Layer 1 only and **never** send any diff to external APIs (`status: "pass"`, `reason: "local_only"`).

### 2.3 Layer 2: Background Lightweight Semantic Layer (`gemini-decision-2`)
Layer 2 only runs when a repository does **not** match `local_only_paths` AND at least one semantic rule is active. Otherwise, `dgate` skips the cloud API completely in 0 ms (`reason: "no_semantic_rules"`).

- **Narrowed Rule Set (`rulesVersion = "v5"`)**:
  - Overreaching cloud rules (`high_severity_logic_or_safety_bug`, `contract_or_api_break`, `companion_test_or_script_drift`) are removed—compilers, type checkers, and real E2E tests own correctness.
  - Deterministic rules (`non_english_code_or_comments`, `inline_unit_tests`) live in Layer 1 and are never sent to the cloud.
  - Built-in Layer 2 rules run in `with_docs` mode by default:
    - `doc_or_spec_contradiction`
    - `doc_drift_needs_update`
    - `undocumented_workaround_or_deviation` (checks that new non-standard workarounds include both an inline English `@invariant` comment and a matching repository doc entry; opt into doc-less repos via `[rules.undocumented_workaround_or_deviation] mode = "all"`).
  - Users can add cross-repo custom semantic rules under `[rules.<name>]` in `config.toml`.
- **Silent `VERIFY` Protocol (No Human Interruptions)**:
  - Single threshold `threshold` (default `0.75`). There is no gray-zone `ask_user` / `NEEDS_USER_DECISION` popup.
  - When a Layer 2 rule scores `>= threshold`, `dgate` exits `2` (`status: "verify"`) and sends a restrained `[dgate] VERIFY` message to the main AI:
    - Explicitly states `dgate` cannot see conversation history or the user's original intent.
    - Asks the main AI to self-verify against full context: silently fix genuinely missed docs or add an `@invariant` comment + doc entry for new non-standard workarounds.
    - If false positive or explicitly requested by the user, instructs the AI **not** to blindly rewrite code—silently run `dgate --dismiss current --reason "<brief reason>" --evidence <documented|user-requested|false-positive>` to pass.
    - Never surfaces internal `dgate` hashes, scores, or approval menus to the user.
- **Why `POST /v1beta/decisions` (`gemini-decision-2`)**:
  - Zero output tokens (~350–830 ms end-to-end), parallel isolated `noul` questions in one forward pass, calibrated `[0, 1]` probabilities, and a default `37,500` input token budget (75% of Google AI Studio's free-tier `50,000 TPM`).

### 2.4 Cache, `--dismiss`, Anti-Loop, and Fail-Open Safeguards
- **Git-internal cache**: stored at `.git/.dgate_cache.json` so `git status` stays clean.
- **Silent dismissal (`--dismiss <diff_hash|current> --reason "..." [--evidence <kind>]`)**: records `dismissed:<diff_hash>` with the reason so identical diffs pass in 0 ms (`--allow` remains a deprecated alias, and legacy `approved:<diff_hash>` entries are still honored). Covers both Layer 2 `VERIFY` dismissals and user-authorized `@invariant` unlocks.
  - **Evidence-gated dismissals**: `--evidence documented` makes dgate verify the claim itself against the diff—it is accepted only when the diff adds an `@invariant` rationale comment or changes a doc file, and rejected (exit `1`, diff stays blocked) otherwise. It is refused outright for a historical hash, since only `current` can be verified. `--evidence user-requested` and `--evidence false-positive` label claims that live in the conversation or a gate error (which dgate never sees) and are recorded as unverified. Omitting `--evidence` keeps the old behavior (unverified self-claim) and prints a stderr note. The chosen evidence is stored on the cache entry and in the audit event.
  - **One dismissal, one audit event**: the `--dismiss` call itself records the `dismissed` event; a later cache hit records a `pass` event (not another `dismissed`), so the log reflects how many diffs were actually dismissed rather than how many times they were re-checked.
- **Pass cache**: identical passed Layer 2 diffs return `0` in 0 ms without calling the API.
- **Layer 2 anti-loop cap**: identical Layer 2 `VERIFY` diffs pass automatically after `--max-retries` (default `2`) to prevent infinite Stop-hook loops (never bypasses Layer 1 deterministic locks).
- **Layer 2 API retry & fail-open default**: any Layer 2 API failure (network error, per-attempt timeout, non-2xx HTTP status, response decode error, or API policy block) is retried up to `--max-retries` extra times (default `2`, i.e. up to 3 total attempts; `0` disables retries) with exponential backoff starting at `--retry-backoff-base` (default `5.0`s; `0` disables sleeping) and capped at `--retry-backoff-max` (default `10.0`s; clamped up to base if base > max). Missing API keys return immediately without retrying. After retries are exhausted, `dgate` warns, records `fail_open` in the audit log (without caching a pass), and exits `0` so local workflows are never bricked (use `--strict-api` in CI to log `error` and exit `1`).

### 2.5 Unified Configuration, Scopes, Project Whitelist & User Profile
- **`~/.config/dgate/config.toml`**: single global TOML config file (override via `--config` / `DGATE_CONFIG_FILE`). Supports optional top-level keys (`model`, `endpoint`, `threshold`, `max_tokens`, `max_retries`, `retry_backoff_base`, `retry_backoff_max`, `timeout`, `lint_reminder`, `local_only_paths`, `log_file`, `log_enabled`, `log_max_bytes`, `allow_project_config`, `bootstrap_prompt`), `[rules.<name>]` tables, and zero-intrusion repository-scoped `[[scopes]]` tables (`path`, `local_only`, `lint_reminder`, `threshold`, `rules`). `[[scopes]]` reuses the symlink-aware matcher from `local.go`, merging multiple matching scopes in order of appearance.
- **Safe-whitelist `<repo>/.dgate/project.toml`** (`internal/dgate/project.go`): optionally loaded when present and `allow_project_config` is enabled (`DGATE_ALLOW_PROJECT_CONFIG` / `allow_project_config`, default `true`). Uses an independent whitelist struct accepting **only** `lint_reminder`, `[rules.<name>]`, and folder-level `[[paths]]` (`match`, `ignore`, `rules`). Any forbidden security/transport key (`api_key`, `endpoint`, `model`, `local_only*`, `log_*`, `bootstrap_prompt`, `threshold`, `max_tokens`, `timeout`, `max_retries`, `retry_backoff_base`, `retry_backoff_max`, `allow_project_config`, `scopes`) is strictly ignored with a stderr warning.
  - **Layer 1 `[[paths]]`**: evaluated per changed file relative to repo root (`dir/**`, `**/*.ext`, `dir/*`, `*.ext`). `ignore = true` marks a tree that is not application source code: it switches off `non_english_code_or_comments` and `inline_unit_tests` while keeping `@invariant` protection active by default (unless explicitly disabled via `[paths.rules.invariant_protection] enabled = false`). Non-source files are never subject to those two rules, so `ignore` is a no-op for them.
  - **Layer 2 `[[paths]]`**: path-specific semantic rules are merged into the active Layer 2 rule set only when at least one changed file in the diff matches `match`.
- **Strict precedence**:
  - The Layer 2 API key is not part of this chain: it is read from `DGATE_GEMINI_API_KEY` in the process environment or in `~/.config/dgate/.env` (sibling of the config file, mode 600). `api_key` in `config.toml` is ignored with a stderr warning; `.dgate/project.toml` cannot supply it at all.
  - Global security & transport settings (`endpoint`, `model`, `local_only_paths`, `local_only`, `log_*`, `bootstrap_prompt`, `allow_project_config`, `threshold`, `max_tokens`, `timeout`, `max_retries`, `retry_backoff_base`, `retry_backoff_max`): `CLI flag > environment variable > global [[scopes]] (local_only / threshold) > global config.toml > built-in default` (`.dgate/project.toml` can never modify these).
  - Rules & `lint_reminder`: `built-in default < global config.toml < matching [[scopes]] < .dgate/project.toml top-level < matching [[paths]] < environment variable / CLI flag`. Overriding only `hint` on a built-in cloud rule preserves its default `with_docs` scope. List-valued fields (`comment_languages`, `punctuation_widths`) are the exception: they are **replaced**, not merged, so a project-level list drops every inherited value; dgate prints a stderr note whenever a project file replaces an inherited list.
- **Automatic lint reminder (`--lint-reminder` / `DGATE_LINT_REMINDER`)**: emits a zero-cost, stack-specific lint reminder when source files change (e.g., `cargo clippy`, `golangci-lint`/`go vet`, `ruff check`, `npm run lint`, `clang-tidy`, `shellcheck`).
- **Concise bootstrap prompt (`bootstrap_prompt` + `dgate context`)**: injected at `SessionStart` with 0 API calls, subject to a hard **1024 non-whitespace character limit** (exit `2` if exceeded). Fresh installs via `install.sh` seed a default `bootstrap_prompt` and the `unnecessary_over_engineering` Layer 2 rule when `~/.config/dgate/config.toml` does not exist yet (never overwriting existing configs).

### 2.6 Non-Intrusive Global Audit Log & `dgate log` (`internal/dgate/audit.go`)
- **XDG state location (zero repo intrusion)**: appends single-line JSONL events to `$XDG_STATE_HOME/dgate/events.jsonl` (default `~/.local/state/dgate/events.jsonl`), configurable via `log_file` / `DGATE_LOG_FILE`, `log_enabled` / `DGATE_LOG_ENABLED`, and `log_max_bytes` (default `5 MiB`, rotates to `<log_file>.1`). Directories use `0700` and log files use `0600`.
- **Metadata only, never source code or secrets**: records `ts` (RFC3339 UTC), canonical `repo`, `event` (`check`, `dismiss`, `hook_agy_stop`, `hook_agy_session_start`, `context`), `status`, `diff_hash`, `mode`, `latency_ms`, `input_tokens`, `layer1_hits` (`{rule, file, line}` only—never source snippets), `layer2_triggered` (`{rule, score}`), `dismiss_reason`, `evidence` (`documented` / `user-requested` / `false-positive`), and redacted `error` (never includes `api_key`).
- **Silent fail-safe**: I/O errors are silently ignored, never alter gate exit codes, and never write to `stdout`.
- **`dgate log`**: queries recent events with `--limit N` (default `20`), `--dismissed`, `--repo <path|.>` (symlink-aware), `--status <status>`, and `--json`. Dismissal lines render the evidence class so a reader can tell a dgate-verified `documented` dismissal from an unverified self-claim (`evidence=documented(verified)` vs `evidence=<none>(unverified)`); rejected claims show `evidence=documented(rejected)`.

### 2.7 Antigravity Native Hook (`dgate hook agy`)
Antigravity's `hooks.json` executes commands in the `hooks.json` directory (passing workspace path via stdin JSON `cwd`/`workspacePaths`) and requires exit `0` with strict protojson on stdout:
- `SessionStart`: runs `dgate context` and emits `{"injectSteps":[{"systemMessage":{"systemMessage":"..."}}]}` (or `{}` when empty).
- `Stop`: passes through non-`NO_TOOL_CALL` termination reasons (`USER_CANCELED`, `ERROR`, `MAX_INVOCATIONS`, ...); otherwise resolves repo from `cwd`/`workspacePaths[0]`, runs the gate, and maps any exit `2` (`BLOCKED` or `VERIFY`) to `{"decision":"continue","reason":"..."}` with exit `0` so the agent resolves it silently in the background.
- Invalid/empty stdin or unsupported events fail open with `{}` and exit `0`.

## 3. CLI, Environment Variables & Hook Reference

### 3.1 Subcommands & Common Flags
- `dgate [--repo <path>] [--range <rev..rev>] [--staged] [--config <path>] [--dry-run] [--json] [--verbose] [--force] [--skip] [--strict-api] [--threshold <0..1>] [--max-tokens <n>] [--max-retries <n>] [--retry-backoff-base <sec>] [--retry-backoff-max <sec>] [--timeout <sec>] [--lint-reminder=true|false]`
- `dgate --dismiss <diff_hash|current> [--reason "<text>"] [--evidence documented|user-requested|false-positive]` (deprecated alias: `--allow`)
- `dgate context [--config <path>]` — emits `bootstrap_prompt` for `SessionStart` hooks (hard limit: 1024 non-whitespace chars).
- `dgate log [--limit <n>] [--dismissed] [--repo <path|.>] [--status <status>] [--json] [--config <path>]` — inspects the global JSONL audit log.
- `dgate hook agy [--config <path>]` — native Antigravity `hooks.json` adapter.

### 3.2 Environment Variables

| Variable | Default | Description |
| --- | --- | --- |
| `DGATE_GEMINI_API_KEY` | `~/.config/dgate/.env` | Google AI Studio API key. Read from the process environment first, then from the `.env` file next to `config.toml`. `config.toml` `api_key` is ignored. Fails open unless `--strict-api` |
| `DGATE_MODEL` | `gemini-decision-2` | Layer 2 model name |
| `DGATE_ENDPOINT` | `https://generativelanguage.googleapis.com/v1beta/decisions` | Decisions API endpoint URL |
| `DGATE_THRESHOLD` | `0.75` | Layer 2 `VERIFY` threshold in `[0, 1]` |
| `DGATE_MAX_TOKENS` | `37500` | Estimated input token budget per request |
| `DGATE_MAX_RETRIES` | `2` | Maximum consecutive Layer 2 `VERIFY` prompts on identical diff before anti-loop pass (never bypasses Layer 1) |
| `DGATE_TIMEOUT` | `15.0` | HTTP timeout in seconds |
| `DGATE_LINT_REMINDER` | `1` | Set to `0` to disable stack-specific lint reminders |
| `DGATE_ALLOW_PROJECT_CONFIG` | `1` | Set to `0` to ignore `<repo>/.dgate/project.toml` globally |
| `DGATE_LOG_FILE` | `$XDG_STATE_HOME/dgate/events.jsonl` | Global JSONL audit log path (fallback `~/.local/state/dgate/events.jsonl`) |
| `DGATE_LOG_ENABLED` | `1` | Set to `0` to disable global audit logging |
| `DGATE_CONFIG_FILE` | `~/.config/dgate/config.toml` | Unified global TOML config file path |
| `DGATE_SKIP` | empty | Set to `1` / `true` / `yes` to temporarily bypass checks |

### 3.3 Hook Templates (`hooks/`)
- `hooks/antigravity-hooks.json` → `~/.gemini/config/hooks.json` (`SessionStart` + `Stop` via `dgate hook agy`)
- `hooks/claude-settings.json` → `~/.claude/settings.json` (`SessionStart` + `Stop`)
- `hooks/omnigent-policy.yaml` → Omnigent global verification gate
- `hooks/git-pre-push.sh` → global Git `core.hooksPath` `pre-push` hook
