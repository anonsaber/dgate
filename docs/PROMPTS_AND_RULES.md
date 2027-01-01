# Prompts & Rules Guide

**English** | [简体中文](PROMPTS_AND_RULES.zh-CN.md)

This guide explains every prompt surface in `dgate` (as of `v2.3.0`), when each one runs, how to write low-false-positive Layer 2 rules, how overrides stack across global and repo configs, and how to decide where a rule belongs. Fresh installs via `install.sh` automatically seed a default `bootstrap_prompt` and the `unnecessary_over_engineering` Layer 2 rule when `~/.config/dgate/config.toml` does not exist yet (never overwriting an existing config).

---

## 1. All Prompt Surfaces at a Glance

`dgate` has **two configurable prompt surfaces** and **three built-in non-editable prompt templates**:

### Configurable Prompt Surfaces

| Surface | Where it lives | Who reads it | Limits & Notes |
| --- | --- | --- | --- |
| **`bootstrap_prompt`** | Global `~/.config/dgate/config.toml` **only** | Your **main coding AI** (injected as system context) | Hard cap of **1024 non-whitespace characters** (exceeding it exits `2` and blocks). Never accepted in `.dgate/project.toml`. |
| **`[rules.<name>]`** | Global `config.toml`, `[[scopes]]`, `<repo>/.dgate/project.toml`, or `[[paths]]` | **Independent Layer 2 judge** (`gemini-decision-2`), with `hint` forwarded to the main AI on `VERIFY` | Uses `instructions`, `true_description`, `false_description`, `hint`, `mode`, and `enabled`. Runs only when the repo is not `local_only`. |

### Built-in Non-Editable Prompt Templates
- **Layer 1 deterministic block messages (`[dgate] BLOCKED`)**: Hard-coded feedback with exact `file:line` locations for `non_english_code_or_comments`, `inline_unit_tests`, and `invariant_protection` (`@invariant` lock). You can toggle these rules or tune `comment_languages` / `punctuation_widths`, but the block wording itself is fixed.
- **Layer 2 `VERIFY` wrapper**: Wraps any triggered Layer 2 rule scores + `hint` and reminds the main AI that `dgate` cannot see conversation history—asking it to fix genuine misses silently or run `dgate --dismiss current --reason "..." --evidence <documented|user-requested|false-positive>`.
- **Stack-specific `lint_reminder`**: Toggled via `lint_reminder = true|false` (CLI `--lint-reminder` / `DGATE_LINT_REMINDER`). Automatically prints a one-line linter reminder (e.g., `go vet`, `cargo clippy`, `ruff check`, `npm run lint`) when source files change.

---

## 2. When Each Prompt Runs (Timing & Why It Matters)

### `SessionStart` (`dgate context` / `dgate hook agy`)
- **What runs**: Injects `bootstrap_prompt` once at the start of a session (in Claude Code, also on `/clear` or `/compact`; in Antigravity, `dgate hook agy` emits `injectSteps[].systemMessage`).
- **Pros**: Zero per-turn overhead, 0 API calls, works offline.
- **Trade-offs**:
  - Edits to `bootstrap_prompt` take effect in **new sessions** (or after `/clear`/`/compact`), not mid-turn.
  - Because it is a soft system prompt inside the main AI's context window, it can gradually fade in long 20–30+ turn conversations.

### `Stop` / `git pre-push` / Manual `dgate`
- **What runs**:
  1. **Layer 1 (local, 0 ms, 0 API calls)**: Scans the current diff deterministically. Any violation exits `2` (`BLOCKED`) and is **never** auto-bypassed by `--max-retries`.
  2. **Layer 2 (cloud judge, `gemini-decision-2`)**: Runs fresh on every uncached diff when the repo is not `local_only` and at least one semantic rule is active.
- **Why this matters**:
  - The Layer 2 judge sees **only** the git diff, relevant repository docs, and active rule definitions—**never** your chat history.
  - Because it starts clean every time, it **never suffers from long-session drift**.
  - **Reliability**: Any Layer 2 API failure (network error, per-attempt `--timeout`, non-2xx HTTP status, decode error, or API policy block) is retried up to `max_retries` extra times (default `2`, i.e. up to 3 attempts) with exponential backoff controlled by `retry_backoff_base` (default `5.0`s) and `retry_backoff_max` (default `10.0`s). If all retries fail, `dgate` **fails open** (logs `fail_open`, exits `0`, does not cache a pass) unless `--strict-api` is set (logs `error`, exits `1`).

---

## 3. Writing Effective Layer 2 Rules (Avoiding False Positives)

Each Layer 2 rule under `[rules.<name>]` is evaluated as an isolated yes/no (`noul`) probability by `gemini-decision-2`. If `P(true) >= threshold` (default `0.75`), `dgate` emits `[dgate] VERIFY`.

### Rule Fields
- **`instructions`** *(required for custom rules)*: A single, concrete yes/no question about the `GIT DIFF` (and `REPOSITORY DOCS`, if present).
- **`true_description`**: What a genuine violation looks like in the diff.
- **`false_description`** *(most important for avoiding false positives)*: What is **allowed** and should NOT trigger.
- **`hint`**: Short actionable instruction shown to the main coding AI when the rule triggers.
- **`mode`**: `"all"` (default for custom rules; runs in every non-local-only repo) or `"with_docs"` (default for the 3 built-in cloud rules; runs only when relevant repo docs are found).
- **`enabled`**: Set `enabled = false` to disable a rule globally, per scope, or per repo/path.

> **Overriding built-in cloud rules**: You can customize `doc_or_spec_contradiction`, `doc_drift_needs_update`, or `undocumented_workaround_or_deviation` without rewriting their prompts—for example, setting only `mode = "all"`, `enabled = false`, or a custom `hint` keeps the built-in `instructions` and criteria intact. Setting `instructions` replaces the question definition.

### The Golden Rule for `false_description`
Because the judge **cannot see your conversation**, an underspecified rule will fire on legitimate engineering work. Always spell out what is **allowed** in `false_description`—especially input validation, error handling, security checks, tests, and necessary modularity.

### Copy-Pasteable Examples (`~/.config/dgate/config.toml`)

#### Example 1: Guard Against Unnecessary Over-Engineering (enabled by default on fresh installs)
```toml
[rules.unnecessary_over_engineering]
mode = "all"
instructions = "Does the GIT DIFF introduce obvious over-engineering or reinvent the wheel where existing helpers, stdlib/native features, or a popular maintained open-source library should be used?"
true_description = "Adds single-use abstractions, unused layers/hooks, or hand-rolled common infrastructure (JSON/TOML/YAML parsing or serialization, hashing/HMAC/PBKDF2/Base64 or other cryptography, SemVer parsing, HTTP protocol handling, CLI argument parsing, UUID generation) where existing helpers, stdlib/native features, or a popular maintained library should be used, without an @invariant in the diff documenting a concrete constraint that forbids the library."
false_description = "Minimal direct code, necessary validation, error handling, security, dedicated tests, needed modularity, use of existing helpers/stdlib/popular maintained libraries, or hand-rolled code whose diff carries an @invariant documenting a concrete constraint (for example supply-chain audit, offline build, or single-file distribution) that forbids using a library."
hint = "Build with building blocks: replace hand-rolled common infrastructure with existing helpers, stdlib/native features, or a popular maintained library, or document the forbidding constraint with @invariant (never cut validation, error handling, or security)."
```

#### Example 2: Prefer Real End-to-End Tests Over Brittle Mocks (optional, commented out in default config)
```toml
[rules.prefer_real_e2e_over_mocks]
mode = "all"
instructions = "Does the GIT DIFF replace or bypass real end-to-end verification with brittle mocks or stubs?"
true_description = "Tests mock out core integration paths instead of exercising real end-to-end behavior."
false_description = "Tests exercise real end-to-end flows or only mock unavoidable external network boundaries."
hint = "Prefer real end-to-end verification over brittle mocks for core integration paths."
```

---

## 4. 4-Layer Scope & Override Precedence

Rule settings merge from broadest to most specific:

```text
Built-in defaults
  → 1. Global [rules.*]              (~/.config/dgate/config.toml)
    → 2. Global [[scopes]]           (~/.config/dgate/config.toml, matched by repo path; later scope wins)
      → 3. Repo [rules.*]            (<repo>/.dgate/project.toml)
        → 4. Repo [[paths]]          (<repo>/.dgate/project.toml, matched by changed file paths)
```

Key behaviors to know:
- **Path-scoped Layer 2 rules** (`[[paths]]` in `.dgate/project.toml`) only activate when **at least one changed file** in the diff matches `match`.
- **List fields replace, never merge**: `comment_languages` and `punctuation_widths` replace any inherited list wholesale (with a stderr note when a project file replaces an inherited list).
- **Security boundary (project whitelist)**: `<repo>/.dgate/project.toml` accepts **only** `lint_reminder`, `[rules.<name>]`, and `[[paths]]`. Untrusted repos can **never** override `bootstrap_prompt` or any global security/transport/timing setting (`api_key`, `endpoint`, `model`, `local_only_paths`, `local_only`, `log_file`, `log_enabled`, `log_max_bytes`, `threshold`, `max_tokens`, `timeout`, `max_retries`, `retry_backoff_base`, `retry_backoff_max`, `allow_project_config`, `scopes`); any forbidden key is ignored with a stderr warning.

---

## 5. Where Should a Rule Live?

| What you want to enforce | Best place | Why |
| --- | --- | --- |
| Communication style, language of replies, decision format, general mindset | **`bootstrap_prompt`** (`config.toml`) | Shapes how the main AI talks to you from turn 1 with 0 API cost. |
| Hard mechanical invariants (English-only code/comments, no inline unit tests, `@invariant` anti-tampering lock) | **Layer 1 built-in rules** | 0 ms, deterministic, exact `file:line`, never bypassed by `--max-retries`. |
| Anti-drift semantic checks (doc/spec sync, undocumented workarounds, brittle mocks, over-engineering) | **Layer 2 `[rules.<name>]`** | Evaluated fresh on every diff by an independent judge; immune to long-session prompt fade. |
| Repo-specific or folder-specific exceptions | **`[[scopes]]`** (no repo files) or **`.dgate/project.toml` `[[paths]]`** | Keeps global rules clean while allowing targeted exceptions or folder-specific checks. |

### Quick Self-Check Commands

```bash
# 1. Preview your injected bootstrap_prompt and verify it stays within the 1024-char limit
dgate context

# 2. Preview which Layer 1 & Layer 2 rules are active for the current diff (0 API calls)
dgate --dry-run
```
