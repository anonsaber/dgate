# dgate

**English** | [简体中文](README.zh-CN.md)

A quiet background guardrail for AI coding tools (**Claude Code**, **Antigravity**, **Codex CLI**, **Omnigent**, and **Git**).

`dgate` lets you stay focused on **what you want built**, instead of constantly babysitting your AI to make sure it didn't forget your rules or break a working workaround.

## What It Solves

- **AI forgets your rules mid-conversation**: After 20+ turns, AI tools often slip back into old habits—leaving non-English comments in code, stuffing unit tests inside production files, or changing behavior without updating docs. `dgate` checks the diff automatically right before the AI wraps up.
- **AI "helpfully" breaks real-world workarounds**: Sometimes code has to look weird because of a legacy proxy, quirky API, or local environment. Add a single `// @invariant: why this must stay` comment above it, and `dgate` locks it—stopping future sessions from "cleaning it up" unless you explicitly ask to change it.
- **Too many tools, too many popups**: Maintain **one** config file for all your AI tools and repos. When `dgate` spots a discipline issue, it talks to the AI in the background so the AI fixes it quietly—never interrupting you with technical review menus.

## Key Features

- **Instant local checks (works offline, no API key needed)**
  - Catches non-English comments/identifiers in source code (Markdown docs, i18n folders, and UI text are fine).
  - Catches inline unit tests placed inside production code files.
  - Locks `@invariant`-marked workarounds so they can't be accidentally rewritten.
- **Smart doc & workaround reminders (recommended — uses a free-tier API key; optional if you want local-only)**
  - Checks whether code changes contradict your repo's docs or missed a doc update.
  - Never pops up a menu for you: it asks the AI to double-check against your conversation—silently fixing real misses, or recording a short reason and moving on if you explicitly asked for the change.
  - Works with no key too: if omitted, `dgate` automatically runs local checks only.
- **Private repos stay 100% local**
  - List sensitive or work directories under `local_only_paths`. Those repos only run local checks and never send code to any external API.
- **Flexible per-repo & per-folder overrides**
  - Adjust rules for specific repos in your global config (no files added to the repo), or opt into a lightweight `.dgate/project.toml` for folder-level exceptions.
- **Built-in activity log (`dgate log`)**
  - Stored outside your repos, with no source code saved. Run `dgate log --dismissed` anytime to see when the AI overrode a warning and why.

## Quick Start

1. **Download `dgate` and put it on your `PATH`**: grab the binary for your OS/architecture from GitHub Releases (macOS arm64/x86_64, Linux arm64/amd64, Windows x86_64) and place it on your `PATH` (e.g. `~/.local/bin/dgate`; to build from source, see [`docs/DEVELOPMENT.md`](docs/DEVELOPMENT.md)).
2. **Create your config file**: copy [`examples/config.example.toml`](examples/config.example.toml) to `~/.config/dgate/config.toml` (recommended: `chmod 600 ~/.config/dgate/config.toml`).
   - **Recommended**: add your Google AI Studio key (`api_key` in the file, or `GEMINI_API_KEY` in your shell) to unlock full doc and workaround reminders.
   - You can also leave it blank if you only want offline local checks.
3. **Connect your AI tool** using a ready-made template from `hooks/`:
   - **Antigravity**: merge [`hooks/antigravity-hooks.json`](hooks/antigravity-hooks.json) into `~/.gemini/config/hooks.json`
   - **Claude Code**: merge [`hooks/claude-settings.json`](hooks/claude-settings.json) into `~/.claude/settings.json`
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

# Explicitly allow the current change once
dgate --dismiss current --reason "intentional change"
```

## Example Config (`~/.config/dgate/config.toml`)

```toml
# Recommended: Google AI Studio key for doc & workaround reminders
# (leave empty or omit to run local checks only; keep file private with chmod 600)
api_key = "your-google-ai-studio-key"

# Private folders: local checks only, never upload diffs
local_only_paths = ["~/work/private", "~/clients/**"]

# Tell your AI how you like to communicate (auto-loaded at session start, max 512 chars)
userinfo = "Keep explanations plain and concise. Lead with what changes for me and concrete options."

# Turn off a built-in rule if you don't want it
#[rules.inline_unit_tests]
#enabled = false
```

For full config options (per-repo `[[scopes]]`, folder-level `.dgate/project.toml`, custom rules, and environment variables), see [`examples/config.example.toml`](examples/config.example.toml) and [`examples/project.example.toml`](examples/project.example.toml).

## Further Reading

- [`docs/FEATURES.md`](docs/FEATURES.md) — Full feature list and boundaries
- [`docs/DESIGN.md`](docs/DESIGN.md) — Architecture, rule priority, and technical details
- [`docs/PAIN_POINTS.md`](docs/PAIN_POINTS.md) & [`docs/SCOPE_REDUCTION.md`](docs/SCOPE_REDUCTION.md) — Why `dgate` is designed this way
- [`docs/DEVELOPMENT.md`](docs/DEVELOPMENT.md) — Building from source, cross-compiling, and running tests

## License

MIT — see [`LICENSE`](LICENSE).
