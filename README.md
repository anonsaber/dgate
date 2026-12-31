# dgate

**English** | [简体中文](README.zh-CN.md)

Two configurable gates for AI-written code, running quietly in the background of **Claude Code**, **Antigravity**, **Codex CLI**, **Omnigent**, and **Git**:

- **Gate 1 — local, deterministic, offline**: checks your diff in milliseconds with no network and no API key (`@invariant` protection plus toggleable/customizable starter checks like comment language and inline tests).
- **Gate 2 — a Decision 2 semantic judge (optional)**: an independent model (`gemini-decision-2`) that reads only your diff and repo docs to catch what static rules can't—doc drift, spec contradictions, undocumented workarounds, and any custom semantic rules you add.

**You write the rulebook; `dgate` makes sure your AI actually remembers it** (*Deterministic First, Semantic Last, Silent Loop*). Instead of imposing someone else's style guide, `dgate` gives you one place to enforce *your* conventions, protect *your* `@invariant` decisions, and resolve drift silently in the background.

---

## Why `dgate` Exists — and What It Deliberately Does NOT Do

Even as frontier coding models keep improving, three practical friction points do not go away:

1. **Long-session rule drift**: Personal rules in `AGENTS.md` / `CLAUDE.md` fade after 20–30 turns or context compaction.
2. **"Helpful" refactors breaking real-world workarounds**: A future session sees quirky code written for a legacy proxy or OS quirk and silently "cleans it up" back into broken textbook code.
3. **Fragmented per-tool, per-repo configs**: Maintaining identical discipline rules across Claude Code, Antigravity, Codex CLI, and dozens of repos does not scale.

**Explicit Non-Goals** (see [`docs/PAIN_POINTS.md`](docs/PAIN_POINTS.md) and [`docs/SCOPE_REDUCTION.md`](docs/SCOPE_REDUCTION.md)):
- **No weak-judge bug hunting**: Compilers, type checkers, linters, and real E2E tests own correctness. `dgate` never lets a context-blind model guess logic bugs or block your strong coding model over code style.
- **No human approval popups**: No `1/2/3` gray-zone menus interrupting your flow. `dgate` talks directly to the AI in the background.
- **No mind-reading**: `dgate` cannot see your chat history; when Layer 2 flags a semantic risk, it explicitly asks the full-context AI to self-verify and fix or `--dismiss`.

---

## How It Works (Trigger Flow)

```text
SessionStart hook  ──▶  dgate context / dgate hook agy  (offline, no API call)
                        Injects your bootstrap_prompt (max 1024 chars) once per session.

AI writes code     ──▶  ... (no per-turn overhead) ...

Stop hook /        ──▶  dgate checks current git diff silently in the background:
git pre-push             1. Layer 1 (local, offline, no API call): deterministic rules + @invariant hard locks.
                            Any hit exits 2 (BLOCKED) with exact file:line — never auto-bypassed.
                         2. Layer 2 (optional, ~1 s): checks doc/spec drift, undocumented workarounds,
                            and your custom semantic rules. Hits exit 2 (VERIFY) for AI self-check.

AI resolves        ──▶  Fixes genuine misses silently, OR runs `dgate --dismiss current --reason "..." --evidence ...`
                        before replying to you. Identical passed/dismissed diffs return 0 immediately from cache.
```

---

## How `dgate` Complements Existing Tools

| Tool | When it runs | What it catches best | What it doesn't solve |
| --- | --- | --- | --- |
| **`AGENTS.md` / `CLAUDE.md`** | Prompt context | High-level project conventions & architecture | Soft prompt fades after 20–30 turns; duplicated per repo |
| **`pre-commit` / Linters** | On commit / manual | Formatting, syntax, static lints | Doesn't stop AI mid-session; can't check doc drift or `@invariant` intent |
| **CI** | After push / PR | Full builds, integration & E2E test suites | Slow feedback loop; doesn't prevent local session drift |
| **`dgate`** | `SessionStart`, `Stop`, `pre-push` | offline `@invariant` locks + local rules + fresh per-diff semantic checks across all tools | Not a compiler, linter, or test suite — complements them |

---

## Layer 2, Cost & Privacy (Transparent by Design)

- **Layer 1 is 100% local and offline**: Works with **no API key** at all. Zero network calls.
- **What Layer 2 actually is**: Optional semantic checks powered by Google AI Studio's **`gemini-decision-2` (Decisions API)** — zero output tokens (~1 s median latency), parallel yes/no probability scoring, works on the **free tier** (`50,000 TPM`; `dgate` caps requests at `37,500` tokens by default). Get a key at `https://aistudio.google.com/apikey`.
- **What leaves your machine (only when Layer 2 is enabled)**: `dgate` sends your **current git diff + matched repository doc snippets** to `generativelanguage.googleapis.com`.
- **Hard privacy boundaries**:
  - Any repo matching `local_only_paths` runs **Layer 1 only** and **never** calls any external API.
  - Repos with no docs and no custom `mode = "all"` rules skip Layer 2 entirely (no API call).
  - The API key lives only in `~/.config/dgate/.env` (`chmod 600`) or `DGATE_GEMINI_API_KEY` — never in `config.toml` or your repos.
  - `dgate log` stores metadata only outside your repos (`~/.local/state/dgate/events.jsonl`, `0600`) — **never source code or secrets**.
  - Transient Layer 2 failures retry automatically (`max_retries = 2`, `retry_backoff_base = 5s`, `retry_backoff_max = 10s`) and **fail open** (exit `0`) unless `--strict-api` is set.

---

## Your Rulebook, Not Ours

`dgate` is a **rule engine**, not an opinionated style guide. Everything shipped out of the box (comment language check, inline-test check, doc-drift check, and the starter `unnecessary_over_engineering` preset) is an **optional starter preset**—nothing is forced on you:
- **Turn off any starter preset**: `[rules.<name>] enabled = false`
- **Match your team's languages**: `comment_languages = ["zh", "ja", "ko"]` (or `"cjk"`), `punctuation_widths = ["halfwidth"]`
- **Define your own semantic rules**: add any `[rules.<name>]` in plain English/TOML—replace or delete the starter presets anytime (see [`docs/PROMPTS_AND_RULES.md`](docs/PROMPTS_AND_RULES.md))
- **Scope without touching repos**: per-repo `[[scopes]]` in `~/.config/dgate/config.toml`
- **Folder-level rules**: optional `<repo>/.dgate/project.toml` with `[[paths]]` (strictly whitelisted — untrusted repos can never override `bootstrap_prompt`, `local_only_paths`, `api_key`, `endpoint`, or timeouts)

---

## What It Looks Like in Practice

**Layer 1 `BLOCKED` (`@invariant` lock, local, no API call):**
```text
[dgate] BLOCKED (Layer 1 local check: 1 issue(s) | diff=a1b2c3d4e5f67890)
  - internal/retry/backoff.go:14 [invariant_protection] // @invariant: Do not replace custom backoff loop with ticker; kernel timers drift under suspend.
    hint: Protected real-world non-standard implementation marked with @invariant; do not refactor it unless explicitly instructed by the user.
  INVARIANT LOCK: This is a real-world non-standard implementation protected by @invariant.
  NEVER refactor it for "best practices" or "code cleanliness".
  Only if the user explicitly asked to lift or change this constraint may you run: dgate --dismiss current --reason "<brief reason>" --evidence user-requested
```

**Layer 2 `VERIFY` (silent AI self-check, ~1 s):**
```text
[dgate] VERIFY (1 rule(s) >= 0.75 | mode=with_docs | 1771 tok | 1187 ms | attempt 1/2 | diff=9f8e7d6c5b4a3210)
  - unnecessary_over_engineering: P(risk)=0.976 (conf=0.98) -> Simplify unnecessary abstractions and avoid reinventing the wheel...
  diff files: internal/billing/datefmt.go
  docs checked: README.md, docs/SPEC.md
  AGENT ACTION (silent background self-check):
    - dgate cannot see conversation history or the user's original intent.
    - Verify against your full context: if docs were genuinely missed or a newly introduced non-standard workaround lacks an @invariant rationale comment and doc entry, fix it silently.
    - If this is a false positive or was explicitly requested by the user, do NOT blindly edit code; silently run:
        dgate --dismiss current --reason "<brief reason>" --evidence <documented|user-requested|false-positive>
```

**Audit trail (`dgate log --dismissed`):**
```text
2026-12-26T10:12:04Z  acme-billing  dismiss  dismissed  reason="legacy proxy documented"  evidence=documented(verified)
2026-12-26T10:15:31Z  acme-billing  dismiss  dismissed  reason="user asked for timeout change"  evidence=user-requested(unverified)
2026-12-26T10:18:09Z  acme-billing  dismiss  rejected  reason="added docs"  evidence=documented(rejected)
```

> **Live Evaluation (`v2.1.0`)**: In a 20-scenario live benchmark against `gemini-decision-2`, Layer 1 scored **4/4**, Layer 2 recall scored **6/6** (`0.931–0.996`), clean code had **0 effective false positives**, and median Layer 2 latency was **987 ms** (**1,585** input tokens). See [`docs/EVALUATION.md`](docs/EVALUATION.md) for full scores and limitations.

---

## Quick Start

**One-line install** (Linux/macOS, uses `curl` and `sha256sum`/`shasum`):

```bash
curl -fsSL https://raw.githubusercontent.com/anonsaber/dgate/main/install.sh | bash
```

The installer verifies SHA-256, installs `dgate` to `~/.local/bin`, writes an **editable starter template** to `~/.config/dgate/config.toml` only when none exists (feel free to edit, replace, or delete any starter preset—it never overwrites an existing file), and optionally wires your AI tools (Antigravity, Claude Code, Codex CLI, Git `pre-push`) and Layer 2 key. For unattended installs, set `DGATE_NONINTERACTIVE=y` and `DGATE_INSTALL_*` / `DGATE_GEMINI_API_KEY` (see [`install.sh`](install.sh)).

**Manual install**:

1. Download the release binary for your OS/arch (or build from source via [`docs/DEVELOPMENT.md`](docs/DEVELOPMENT.md)) and place it on `PATH`.
2. Copy [`examples/config.example.toml`](examples/config.example.toml) to `~/.config/dgate/config.toml` (`chmod 600`). Optionally enable Layer 2 by putting your Google AI Studio key in `~/.config/dgate/.env`:
   ```sh
   echo 'DGATE_GEMINI_API_KEY=your-key' >> ~/.config/dgate/.env
   chmod 600 ~/.config/dgate/.env
   ```
3. Wire your tool using `hooks/`:
   - **Antigravity**: [`hooks/antigravity-hooks.json`](hooks/antigravity-hooks.json) → `~/.gemini/config/hooks.json`
   - **Claude Code**: [`hooks/claude-settings.json`](hooks/claude-settings.json) → `~/.claude/settings.json`
   - **Codex CLI**: [`hooks/codex-hooks.json`](hooks/codex-hooks.json) → `~/.codex/hooks.json`
   - **Omnigent**: [`hooks/omnigent-policy.yaml`](hooks/omnigent-policy.yaml)
   - **Git (`pre-push`)**: [`hooks/git-pre-push.sh`](hooks/git-pre-push.sh) → global Git hooks dir

## Everyday Commands

```bash
dgate                                                               # Check current repo diff
dgate --dry-run                                                     # Preview active rules (0 API calls)
dgate context                                                       # Preview SessionStart bootstrap_prompt
dgate log --dismissed --repo .                                      # Audit AI dismissals & verification status
dgate reconfigure --force --force                                   # Delete config.toml and rewrite defaults (.env untouched)
dgate --dismiss current --reason "workaround documented" --evidence documented   # Verified dismiss (requires @invariant or doc edit)
dgate --dismiss current --reason "user asked" --evidence user-requested          # Unverified self-claim
```

## Minimal Config Example (`~/.config/dgate/config.toml`)

```toml
# Private repos: Layer 1 local checks only, never upload diffs
local_only_paths = ["~/work/private", "~/clients/**"]

# Loaded once at SessionStart across all connected AI tools (max 1024 non-whitespace chars)
bootstrap_prompt = "Keep explanations plain and concise. Lead with impact, options (pros/cons), and your pick."

# Customize or disable any starter preset to match your own conventions
[rules.non_english_code_or_comments]
comment_languages = ["zh", "ja", "ko"]   # or set enabled = false

[rules.inline_unit_tests]
enabled = false                          # e.g., if you prefer Rust-style inline tests

# Add your own Layer 2 semantic rule
[rules.no_raw_sql_concat]
mode = "all"
instructions = "Does the GIT DIFF build SQL queries by string concatenation with user input?"
true_description = "SQL query string concatenates variables instead of using parameterized placeholders."
false_description = "Uses parameterized queries, query builders, or constant SQL strings."
hint = "Use parameterized SQL placeholders instead of string concatenation."
```

See [`examples/config.example.toml`](examples/config.example.toml) and [`examples/project.example.toml`](examples/project.example.toml) for all options.

## Further Reading

- [`docs/PROMPTS_AND_RULES.md`](docs/PROMPTS_AND_RULES.md) — Practical guide to `bootstrap_prompt`, Layer 2 rules, timing, and override precedence
- [`docs/EVALUATION.md`](docs/EVALUATION.md) — 20-scenario `v2.1.0` live evaluation (full scores, latency, and limitations)
- [`docs/FEATURES.md`](docs/FEATURES.md) — Full feature list and boundaries
- [`docs/DESIGN.md`](docs/DESIGN.md) — Architecture, rule priority, and technical details
- [`docs/PAIN_POINTS.md`](docs/PAIN_POINTS.md) & [`docs/SCOPE_REDUCTION.md`](docs/SCOPE_REDUCTION.md) — Why `dgate` is designed this way
- [`docs/DEVELOPMENT.md`](docs/DEVELOPMENT.md) — Building from source, cross-compiling, and running tests

## License

MIT — see [`LICENSE`](LICENSE).
