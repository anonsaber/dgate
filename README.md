# dgate

**English** | [简体中文](README.zh-CN.md)

Two gates for AI-written code, running quietly in the background of **Claude Code**, **Antigravity**, **Codex CLI**, **Omnigent**, and **Git**:

- **Gate 1 — local, deterministic, offline**: hard rules checked on the diff in milliseconds, no network, no API key. Comment language, inline unit tests, and `@invariant`-locked workarounds either pass or block.
- **Gate 2 — a Decision 2 semantic judge**: an independent model (`gemini-decision-2`) that reads only the diff and your docs, and catches what rules can't — doc drift, contradictions, undocumented workarounds, over-engineering.

`dgate` lets you stay focused on **what you want built**, instead of constantly babysitting your AI to make sure it didn't forget your rules or break a working workaround.

## What It Solves

- **AI forgets your rules mid-conversation**: After 20+ turns, AI tools often slip back into old habits—leaving non-English comments in code, stuffing unit tests inside production files, or changing behavior without updating docs. `dgate` checks the diff automatically right before the AI wraps up.
- **AI "helpfully" breaks real-world workarounds**: Sometimes code has to look weird because of a legacy proxy, quirky API, or local environment. Add a single `// @invariant: why this must stay` comment above it, and `dgate` locks it—stopping future sessions from "cleaning it up" unless you explicitly ask to change it.
- **One rules file across every tool and repo**: Maintain a single rules file for all your AI tools and repos. When `dgate` spots a discipline issue, it tells the AI directly in the background so the AI fixes it before replying to you.

## Key Features

- **Instant local checks (works offline, no API key needed)**
  - Catches comments/identifiers in languages you didn't allow (English by default; `comment_languages` can allow Chinese/Japanese/Korean, `punctuation_widths` controls fullwidth punctuation). Markdown docs, i18n folders, and UI text are fine.
  - Catches inline unit tests placed inside production code files.
  - Locks `@invariant`-marked workarounds so they can't be accidentally rewritten.
- **Smart doc & workaround reminders (recommended — uses a free-tier API key; optional if you want local-only)**
  - Checks whether code changes contradict your repo's docs or missed a doc update.
  - Runs quietly in the background: it asks the AI to double-check against your conversation—fixing real misses automatically, or recording a short reason and moving on if you explicitly asked for the change.
  - Works with no key too: if omitted, `dgate` automatically runs local checks only. Transient Layer 2 API failures are retried automatically (`max_retries`, default `2`, with configurable `retry_backoff_base` / `retry_backoff_max`, default `5s`–`10s`) before falling back to local checks (or exiting `1` with `--strict-api`).
- **One bootstrap prompt for every tool**
  - Set `bootstrap_prompt` once (max 1024 chars) and each connected AI tool loads it at session start — how you like explanations, what to lead with, what to skip. The default config also ships an `unnecessary_over_engineering` Layer 2 rule that pushes back on gold-plating.
- **Private repos stay 100% local**
  - List sensitive or work directories under `local_only_paths`. Those repos only run local checks and never send code to any external API.
- **Flexible per-repo & per-folder overrides**
  - Adjust rules for specific repos in your global rules file (no files added to the repo), or opt into a lightweight `.dgate/project.toml` for folder-level exceptions.
- **Built-in activity log (`dgate log`)**
  - Stored outside your repos, with no source code saved. Run `dgate log --dismissed` anytime to see when the AI overrode a warning, why, and whether dgate was able to verify the reason (`evidence=documented(verified)`) or only recorded an unverifiable self-claim.

## Quick Start

**One-line install** (Linux/macOS, uses `curl` and `sha256sum`/`shasum`):

```bash
curl -fsSL https://raw.githubusercontent.com/anonsaber/dgate/main/install.sh | bash
```

The installer downloads the latest release for your platform, verifies its SHA-256 checksum, puts the `dgate` binary on your `PATH` (default `~/.local/bin`), seeds a default `~/.config/dgate/config.toml` (with a concise `bootstrap_prompt` and the `unnecessary_over_engineering` Layer 2 rule when no config exists yet—never overwriting an existing file), and walks you through connecting your AI tools (Antigravity, Claude Code, Codex CLI, and the global Git `pre-push` hook) plus the optional Layer 2 smart reminders—all questions are optional and it never touches your other settings. For unattended/scripted installs, set `DGATE_NONINTERACTIVE=y` and the `DGATE_INSTALL_*` / `DGATE_GEMINI_API_KEY` environment variables (see the header comments of [`install.sh`](install.sh)).

**Manual install** (if you prefer doing it by hand):

1. **Download `dgate` and put it on your `PATH`**: grab the binary for your OS/architecture from GitHub Releases (macOS arm64/x86_64, Linux arm64/amd64, Windows x86_64) and place it on your `PATH` (e.g. `~/.local/bin/dgate`; to build from source, see [`docs/DEVELOPMENT.md`](docs/DEVELOPMENT.md)).
2. **Create your rules file**: copy [`examples/config.example.toml`](examples/config.example.toml) to `~/.config/dgate/config.toml` (recommended: `chmod 600 ~/.config/dgate/config.toml`).
   - **Recommended**: add your Google AI Studio key to unlock full doc and workaround reminders. It goes in a separate secret file, never in the TOML:
     ```sh
     echo 'DGATE_GEMINI_API_KEY=your-key' >> ~/.config/dgate/.env
     chmod 600 ~/.config/dgate/.env
     ```
     An exported `DGATE_GEMINI_API_KEY` in your shell or CI overrides the file.
   - You can also skip it if you only want offline local checks.
3. **Connect your AI tool** using a ready-made template from `hooks/`:
   - **Antigravity**: merge [`hooks/antigravity-hooks.json`](hooks/antigravity-hooks.json) into `~/.gemini/config/hooks.json`
   - **Claude Code**: merge [`hooks/claude-settings.json`](hooks/claude-settings.json) into `~/.claude/settings.json`
   - **Codex CLI**: merge [`hooks/codex-hooks.json`](hooks/codex-hooks.json) into `~/.codex/hooks.json`
   - **Omnigent**: attach [`hooks/omnigent-policy.yaml`](hooks/omnigent-policy.yaml)
   - **Git (`pre-push`)**: copy [`hooks/git-pre-push.sh`](hooks/git-pre-push.sh) into your global Git hooks folder

## Everyday Commands

```bash
# Check changes in the current repo
dgate

# Preview what would be checked (no network call)
dgate --dry-run

# See recent checks, or review why the AI dismissed a reminder
dgate log
dgate log --dismissed --repo .

# Explicitly allow the current change once (recorded as an unverified self-claim)
dgate --dismiss current --reason "intentional change"

# Better: let dgate verify the claim itself. Accepted only if the diff adds an
# @invariant rationale comment or changes a doc file; otherwise it is rejected.
dgate --dismiss current --reason "workaround documented" --evidence documented
```

## Example Rules File (`~/.config/dgate/config.toml`)

```toml
# The Layer 2 API key is NOT set here. It lives in a separate secret file:
#   ~/.config/dgate/.env  ->  DGATE_GEMINI_API_KEY=your-google-ai-studio-key
#   chmod 600 ~/.config/dgate/.env
# Leave it out to run local checks only. `api_key` in this file is ignored.

# Private folders: local checks only, never upload diffs
local_only_paths = ["~/work/private", "~/clients/**"]

# Tell your AI how you like to communicate (auto-loaded at session start, max 1024 chars)
bootstrap_prompt = "Keep explanations plain and concise. Lead with what changes for me and concrete options."

# Turn off a built-in rule if you don't want it
#[rules.inline_unit_tests]
#enabled = false
```

For full rules file options (per-repo `[[scopes]]`, folder-level `.dgate/project.toml`, custom rules, and environment variables), see [`examples/config.example.toml`](examples/config.example.toml) and [`examples/project.example.toml`](examples/project.example.toml).

## Further Reading

- [`docs/PROMPTS_AND_RULES.md`](docs/PROMPTS_AND_RULES.md) — Practical guide to `bootstrap_prompt`, Layer 2 rules, timing, and override precedence
- [`docs/EVALUATION.md`](docs/EVALUATION.md) — 20-scenario `v2.1.0` live evaluation (Layer 1: 4/4, Layer 2 recall: 6/6, 0 effective false positives on clean code, median 987 ms / 1,585 tokens)
- [`docs/FEATURES.md`](docs/FEATURES.md) — Full feature list and boundaries
- [`docs/DESIGN.md`](docs/DESIGN.md) — Architecture, rule priority, and technical details
- [`docs/PAIN_POINTS.md`](docs/PAIN_POINTS.md) & [`docs/SCOPE_REDUCTION.md`](docs/SCOPE_REDUCTION.md) — Why `dgate` is designed this way
- [`docs/DEVELOPMENT.md`](docs/DEVELOPMENT.md) — Building from source, cross-compiling, and running tests

## License

MIT — see [`LICENSE`](LICENSE).
