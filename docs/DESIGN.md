# dgate Design Document

## 1. Problem Statement

AI coding agents frequently miss cross-cutting consistency issues right before finishing a turn or pushing code:
- Code contradicts repository specs/docs, or changes behavior without updating docs.
- Signature/contract changes leave companion tests, probes, or helper scripts stale.
- Tests drift toward inline boilerplate unit tests instead of separated E2E/core tests, or non-English comments sneak into source files.

Common workarounds break down in daily multi-repo workflows:
- **Per-repo `AGENTS.md` checklists**: easy to forget, drift across repos, and rely on the same model self-policing its own output.
- **Dedicated read-only review subagent**: not every harness has a read-only member, and full generative LLM review adds seconds of latency, verbose nitpicking, and token overhead.
- **Static linters alone**: cannot judge semantic contradictions between code diffs and Markdown specs or companion scripts.

## 2. Core Design Choices

### 2.1 Standalone Go Binary with a Single TOML Dependency
`dgate` is written in pure Go (standard library: `net/http`, `encoding/json`, `os/exec`, `crypto/sha256`, `flag`) plus a single zero-transitive-dependency TOML parser (`github.com/BurntSushi/toml`) for the unified `config.toml`. It compiles to a ~5 MB static single binary (`CGO_ENABLED=0`, `make cross`) for macOS, Linux, and Windows with <5 ms cold startup—ideal for high-frequency global Agent `Stop` hooks across **Claude Code**, **Antigravity (`agy`)**, **Codex CLI**, **Omnigent**, and **Git `pre-push`** without requiring Python or per-repo config.

### 2.2 Why `gemini-decision-2` (`POST /v1beta/decisions`)
Instead of asking a generative LLM to write prose review comments and then trying to parse them:
- **Zero output tokens**: only input tokens are billed; latency is ~350–830 ms end-to-end.
- **Parallel isolated `noul` questions**: all rules run in one forward pass over the shared diff/context without cross-contaminating each other.
- **Calibrated `[0, 1]` probabilities**: enables clean numerical thresholds instead of brittle keyword matching.
- **Free-tier budget**: default `DGATE_MAX_TOKENS=37500` targets 75% of Google AI Studio's free-tier `50,000 TPM` limit, using a calibrated `2.4 chars/token` estimator (tuned against real Rust/Python diff tokenization).

### 2.3 Zero-Config Context Sniffing & Graceful Degradation
Every repository is different—some have rich `docs/` or `spec/` trees, while others have no docs at all:
1. **Diff extraction**: collects `git diff HEAD` (plus small untracked text files, or `--range` / `--staged`), automatically stripping lockfiles, build directories, and binary artifacts.
2. **Doc discovery (`with_docs` vs `no_docs`)**: scans tracked files in common doc locations (`docs/`, `spec/`, `kb/`, `adr/`, `README.md`, `ACCEPTANCE.md`, etc.), splits Markdown by headings, and ranks sections by keyword overlap with changed paths and diff symbols.
   - If relevant doc excerpts exist → `with_docs` mode (includes `doc_or_spec_contradiction` and `doc_drift_needs_update`).
   - If no docs exist → `no_docs` mode (omits doc questions completely so the model never hallucinates doc checks).
3. **Companion context**: automatically pulls up to 4 related test/probe/caller files matching changed module stems so contract breaks and stale probes are visible in one shot.

### 2.4 Three-Zone Calibrated Gating & Agent-User Negotiation
Hooks typically run without an interactive TTY, so `dgate` never blocks on `stdin`. Instead, it uses calibrated probabilities to coordinate cleanly with the host Agent:

| Probability Band | Status | Exit Code | Behavior |
| --- | --- | --- | --- |
| `< 0.45` (`DGATE_ASK_THRESHOLD`) | `pass` | `0` | Silent pass; cached in `.git/.dgate_cache.json`. |
| `0.45 ~ 0.75` (borderline) | `ask_user` | `2` | Emits `[dgate] NEEDS_USER_DECISION` telling the Agent **not** to blindly rewrite code, and instead offer interactive choices to the user: (1) Fix, (2) Allow once via `dgate --allow <diff_hash>`, (3) Adjust/disable rule in `~/.config/dgate/config.toml`. |
| `>= 0.75` (`DGATE_THRESHOLD`) | `block` | `2` | Emits `[dgate] BLOCKED` with rule hints and inspected files so the Agent fixes directly without interrupting the user. |

### 2.5 Anti-Loop, Anti-Nag, and Fail-Open Safeguards
- **Git-internal cache**: stored at `.git/.dgate_cache.json` so `git status` stays clean.
- **Pass cache**: identical passed diffs return `0` in 0 ms without calling the API.
- **User approval**: `dgate --allow <diff_hash>` (or `dgate --allow current`) records `approved:<diff_hash>` so the next hook run passes immediately.
- **Anti-loop cap**: identical `block` diffs pass automatically after `--max-retries` (default `2`) to prevent infinite Stop-hook loops.
- **Anti-nag cap**: identical `ask_user` diffs prompt the user at most once.
- **Fail-open default**: missing `GEMINI_API_KEY` or transient network errors warn and exit `0` so local workflows are never bricked (use `--strict-api` in CI to fail closed).

### 2.6 Built-in Engineering Preferences & Global Extensibility
- `inline_or_low_value_tests`: prefers separated E2E tests or necessary separated unit tests over inline source-file test blocks and trivial boilerplate unit tests.
- `non_english_code_or_comments`: enforces English identifiers, comments, and docstrings in source files while explicitly allowing localized Markdown docs, UI copy, and i18n adapters.
- `undocumented_workaround_or_deviation`: detects intentional deviations from standard best practices or environment-constrained workarounds and requires **both** an explicit English rationale comment in code **and** a recorded entry in repository docs. Once both are present, future audits (including `high_severity_logic_or_safety_bug`) recognize the deviation as an accepted constraint rather than repeatedly flagging it.
- **Automatic lint reminder (`--lint-reminder` / `DGATE_LINT_REMINDER`)**: whenever source code files are modified, `dgate` inspects changed file extensions and emits a zero-cost, stack-specific lint reminder (e.g., `cargo clippy`, `golangci-lint`/`go vet`, `ruff check`, `npm run lint`, `clang-tidy`, `shellcheck`) without blocking or adding API tokens.
- **Concise user profile (`config.toml` `userinfo` + `dgate context`)**: `dgate context` (wired to `SessionStart`) injects the user's background and communication style (e.g., vibe coding, plain-language conclusions) upfront with 0 API calls, and `NEEDS_USER_DECISION` forwards it so borderline options are explained in plain language. To prevent prompt bloat, `dgate` enforces a **hard 512 non-whitespace character limit** (exit `2` if exceeded).
- `~/.config/dgate/config.toml`: a single unified TOML config file for global preferences. Optional top-level settings (`model`, `endpoint`, `api_key`, `threshold`, `ask_threshold`, `max_tokens`, `max_retries`, `timeout`, `lint_reminder`, `userinfo`) and `[rules.<name>]` tables allow adding custom cross-repo rules or disabling built-in rules (`enabled = false`) without modifying any project repository. Resolution order is strictly `CLI flag > environment variable > config.toml > built-in default`, so an explicit zero value in `config.toml` (e.g. `lint_reminder = false`) still overrides the default. The API key resolves as `GEMINI_API_KEY` env var > `api_key` in config.toml > empty (fail-open unless `--strict-api`).

### 2.7 Antigravity Native Hook (`dgate hook agy`)
Antigravity's `hooks.json` differs from Claude Code: the hook process CWD is the directory containing `hooks.json` (the workspace path arrives via stdin JSON `cwd`/`workspacePaths`), and hooks must exit `0` with strict protojson on stdout (a non-zero exit fails open and loses the message). The `dgate hook agy` subcommand adapts:
- `SessionStart`: runs the `dgate context` logic and, when a userinfo message exists, emits `{"injectSteps":[{"systemMessage":{"systemMessage":"..."}}]}`; otherwise `{}`.
- `Stop`: non-`NO_TOOL_CALL` termination reasons (`USER_CANCELED`, `ERROR`, `MAX_INVOCATIONS`, ...) pass through untouched; otherwise it resolves the repo from `cwd` (falling back to `workspacePaths[0]`), runs the gate, and on a blocked/ask_user result (exit `2`) emits `{"decision":"continue","reason":"..."}` so the agent turn resumes with the gate feedback; everything else emits `{}`.
- Invalid/empty stdin or unsupported events fail open with `{}` and exit `0`.
