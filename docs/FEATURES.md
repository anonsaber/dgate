# dgate Feature Inventory & Scope Boundaries

> This document strips away marketing framing and lists the concrete capabilities `dgate` provides and the explicit boundaries it enforces to prevent scope creep.  
> Related docs: [`PAIN_POINTS.md`](PAIN_POINTS.md) (core pain points) | [`SCOPE_REDUCTION.md`](SCOPE_REDUCTION.md) (scope reduction & evolution) | [`DESIGN.md`](DESIGN.md) (architecture & reference) | [`DEVELOPMENT.md`](DEVELOPMENT.md) (building & testing).

---

## 1. Core Capabilities

### 1. Local Deterministic Hard Locks (Layer 1: 0 ms, 0 API, exact `file:line`)

Directly scans added/modified/deleted lines in `git diff` (skipping lockfiles, build directories, and binary files). Violations exit `2` in the background with exact `file:line` locations and source snippets—zero network dependency, never bypassed by `--max-retries`:

1. **English source code & comments (`non_english_code_or_comments`)**: flags non-English identifiers, comments, and Python docstrings in added source lines (with optional `comment_languages` for `zh`/`ja`/`ko`/`cjk` and `punctuation_widths` for fullwidth/halfwidth punctuation) while automatically exempting Markdown docs, common i18n paths, and localized UI string literals (including multi-line strings).
2. **No inline unit tests (`inline_unit_tests`)**: blocks inline unit test blocks inside production source files (e.g., Rust `#[cfg(test)]` / `mod tests`, Go/Python/JS inline test suites) while exempting dedicated test directories and test files.
3. **`@invariant` anti-tampering hard lock (`invariant_protection`)**: protects real-world non-standard implementations annotated directly above the code (e.g., `// @invariant(real-world): <reason>`). Modifying or deleting the marker line or its adjacent protected code block immediately hard-blocks in 0 ms so later sessions cannot "clean it up" back into textbook code unless the user explicitly authorizes lifting the constraint via `--dismiss`.

---

### 2. Background Silent Semantic Guard (Layer 2: `gemini-decision-2`, recommended)

Acts as a lightweight smoke detector rather than an authoritative code judge. Runs only when a repo is not local-only and at least one semantic rule applies (repos with no docs and no custom rules skip the cloud API in 0 ms):

- **Only 3 contract categories that static tools cannot check**:
  1. **Doc/spec drift (`doc_drift_needs_update`, `doc_or_spec_contradiction`)**: enabled automatically when relevant repo docs are found.
  2. **Undocumented real-world workarounds (`undocumented_workaround_or_deviation`)**: reminds the AI to add an inline `@invariant` rationale comment and doc entry so new compromises enter Layer 1 protection.
  3. **Custom semantic rules (`[rules.<name>]`)**: e.g., catching over-engineering / wheel-reinvention (`unnecessary_over_engineering`, seeded by default on fresh `install.sh` installs without overwriting existing configs) or brittle mocks in core paths (`prefer_real_e2e_over_mocks`).
- **Silent self-verification loop (no human popups)**: emits a restrained `[dgate] VERIFY` reminder to the main AI rather than showing `1/2/3` approval menus to the user—the AI fixes genuine omissions silently, or silently runs `dgate --dismiss current --reason "<brief reason>" --evidence <documented|user-requested|false-positive>` when a change was explicitly requested, is a false positive, or has been documented. With `--evidence documented`, dgate verifies the claim itself against the diff (added `@invariant` comment or changed doc file) and rejects dismissals that assert documentation the diff does not contain.
- **Automatic retries & graceful offline degradation**: works with an API key by default (recommended), automatically retries transient Layer 2 API failures up to `--max-retries` times (default `2`, with optional `--retry-backoff-base` / `--retry-backoff-max`, default `5s`–`10s`), and falls back to Layer 1 local checks when no key is set or retries are exhausted (use `--strict-api` to fail closed with exit `1`).

---

### 3. Cross-Agent Single Config, Privacy Isolation & Repo/Folder Rules

- **Single source of truth (`~/.config/dgate/config.toml`)**: manages rules, thresholds, privacy paths, audit logging, and user profile across **Claude Code, Antigravity (`dgate hook agy`), Codex CLI, Omnigent, and Git `pre-push`** without duplicating `AGENTS.md` across repos.
- **Privacy isolation (`local_only_paths`)**: repos matching configured directory prefixes, `~`, `/**`, or symlink-aware globs run Layer 1 only and **never** send diffs externally.
- **Zero-intrusion repo scopes (`[[scopes]]`)**: customize `local_only`, `lint_reminder`, `threshold`, and rule overrides per repo path inside global `config.toml` without placing any file inside business repositories.
- **Safe-whitelist project config (`<repo>/.dgate/project.toml` + `[[paths]]`)**: optional single project file supporting repo-wide `[rules.*]`, `lint_reminder`, and folder-level `[[paths]]` (`dir/**`, `**/*.ext`, `dir/*`, `*.ext`). `ignore = true` skips English and inline-test checks while keeping `@invariant` protection enabled by default. An independent whitelist struct strictly rejects global security/transport keys (`api_key`, `endpoint`, `model`, `local_only*`, `log_*`, `bootstrap_prompt`, `threshold`, etc.), and `allow_project_config = false` disables project files globally.

---

### 4. Non-Intrusive Global Audit Log & `dgate log`

- **External XDG state directory (zero repo clutter)**: appends single-line JSONL records to `$XDG_STATE_HOME/dgate/events.jsonl` (fallback `~/.local/state/dgate/events.jsonl`), with `0700` dir / `0600` file permissions and automatic rotation to `.1` at `log_max_bytes` (default `5 MiB`). I/O errors fail silently without altering exit codes or polluting `stdout`.
- **Metadata only, never source code or secrets**: `layer1_hits` stores only `{rule, file, line}` (never source snippets), and `error` automatically redacts `api_key`.
- **On-demand inspection**: `dgate log` supports `--limit`, `--dismissed` (audit AI self-dismissal reasons), `--repo <path|.>` (symlink-aware), `--status`, and `--json`. Each dismissal shows whether dgate verified the claim (`evidence=documented(verified)`) or recorded an unverifiable self-claim (`evidence=<none>(unverified)`), so you can tell checked dismissals from bare assertions.

---

### 5. Anti-Loop & Local Cache (`.git/.dgate_cache.json`)

- Stored inside `.git/` so `git status` stays clean.
- Identical passed or `--dismiss`ed diffs return `0` in 0 ms.
- Identical Layer 2 `VERIFY` prompts automatically bypass after `--max-retries` (default `2`) so hooks never trap an agent in an infinite loop (never bypasses Layer 1 hard locks).

---

## 2. Two Zero-Cost Helpers (Both Toggleable)

1. **Unified bootstrap prompt injection (`dgate context`)**: injects `bootstrap_prompt` from `config.toml` on `SessionStart` with 0 API calls (hard cap: 1024 non-whitespace characters).
2. **Stack-specific lint reminders (`lint_reminder`)**: emits a zero-cost reminder for the modified language stack (e.g., `go vet`, `cargo clippy`, `ruff check`, `npm run lint`, `clang-tidy`, `shellcheck`); silent on doc-only diffs.

---

## 3. Explicit Non-Goals (Scope Guardrails)

- **No deep logic bug, null-safety, security vulnerability, or API-break guessing** (owned by deterministic compilers, type checkers, and real E2E tests).
- **No human-facing gray-zone `1/2/3` technical review popups** (all AI discipline loops resolve silently in the background).
- **No heavy multi-model generative review pipelines** (keep a lightweight, fast-starting static single binary).

---

## 4. Long-Term Lifecycle Outlook

| Tier | Components | Long-Term Durability |
| :--- | :--- | :--- |
| **Long-term durable** | Layer 1 local deterministic locks + `@invariant` anti-tampering + cross-agent single config + audit log | Solves deterministic guardrails, private real-world constraints, and cross-vendor config fragmentation; stays valuable as models improve |
| **Mid-term / pluggable** | Layer 2 cloud semantic reminders (`gemini-decision-2`) | High ROI against long-session drift today; cleanly disableable or swappable with any low-latency backend in the future |
