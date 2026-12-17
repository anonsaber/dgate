# dgate Scope Reduction & Evolution Blueprint

> This document records the critical review of the original `dgate` architecture and the **scope-reduction checklist and pro-cyclical refactor** that produced the current two-layer design.  
> Related docs: [`PAIN_POINTS.md`](PAIN_POINTS.md) (core pain points) | [`FEATURES.md`](FEATURES.md) (feature inventory) | [`DESIGN.md`](DESIGN.md) (current implementation).

## 1. Why Scope Reduction Was Necessary

As frontier models and coding agents get stronger, an overly broad lightweight classifier becomes **counter-cyclical** (stronger main models suffer *more* friction and negative optimization):

1. **Information asymmetry ("weak referee blocking a strong player")**: a lightweight classifier reading only a truncated `git diff` and keyword-matched doc snippets has **no visibility into the user's original prompt or conversation history**. When a strong agent follows an explicit user request to deviate or refactor, a context-blind classifier produces false positives.
2. **"Zero output tokens" is a double-edged sword (scores without evidence)**: Decisions API (`noul`) returns only `[0, 1]` probabilities without pinpointing a file, line, or specific clause. Returning generic hints to a strong agent induces **sycophantic over-correction**, turning working code worse.
3. **Gray-zone popups (`NEEDS_USER_DECISION`) tax human attention**: surfacing `0.45 ~ 0.75` scores, `diff_hash`, and `1/2/3` menus dumps AI supervision right back onto the human.
4. **Always-on cloud uploads create privacy & single-vendor risk**: sending every repo's diff to an external API blocks adoption in private or commercial repositories and creates an unnecessary hard dependency on a single cloud endpoint.

---

## 2. Explicit Scope Reduction Checklist

### 1. Delete 3 Overreaching Cloud Semantic Rules

Removed completely from cloud `gemini-decision-2` classification (`internal/dgate/rules.go`):

| Removed Rule | Why It Was Removed | Right Owner |
| :--- | :--- | :--- |
| `high_severity_logic_or_safety_bug` | A zero-output, no-CoT classifier has poor recall on subtle logic bugs missed by frontier agents while causing painful false positives | Real E2E tests; strong reasoning model with full evidence when deep review is needed |
| `contract_or_api_break` | Guessing contract breaks from a few companion files is unreliable and redundant | Deterministic compiler / type checker |
| `companion_test_or_script_drift` | No need to probabilistically guess whether tests or scripts will break | Running the actual tests and probe scripts |

### 2. Move Deterministic Pattern Rules Back to Local Execution

Pattern-matching rules should never pay cloud LLM latency or suffer probabilistic noise:

- `non_english_code_or_comments` → **Layer 1 local engine**: scans added source lines for non-English identifiers, comments, and Python docstrings (exempting Markdown docs, i18n paths, and localized UI strings) in **0 ms, 0 API calls, exact `file:line`**.
- `inline_unit_tests` (moved from `inline_or_low_value_tests`) → **Layer 1 local engine**: scans added lines in production source files for inline test blocks (e.g., Rust `#[cfg(test)]` / `mod tests`, Go/Python/JS inline suites) in **0 ms, exact `file:line`**.

### 3. Remove Human-Facing Gray-Zone Popups (`ask_user` / `NEEDS_USER_DECISION`)

- Eliminated the `0.45 ~ 0.75` popup flow (`ask_threshold`, `DGATE_ASK_THRESHOLD`, `NEEDS_USER_DECISION`).
- All pure AI discipline and workflow checks run in a **silent background loop (`gate <-> main AI`)**: humans see clean final deliverables, never `diff_hash`, probabilities, or review menus.

### 4. Keep `Stop` Hooks Fast and Skip Cloud Calls When Unneeded

- Layer 1 runs locally in 0 ms on every check.
- Layer 2 skips the cloud API completely (0 ms, 0 calls) whenever the repo matches `local_only_paths` / `scope.local_only`, or when 0 semantic rules apply (e.g., doc-less repos with no custom rules).

---

## 3. The Pro-Cyclical Two-Layer Architecture

`dgate`'s focused identity is:  
**A cross-agent "local deterministic hard lock + background silent memory guard" (*Deterministic First, Semantic Last, Silent Loop*).**

### Layer 1: Local Deterministic Hard Engine (0 ms, 0 API, exact `file:line`, silent hard block)

1. **Personal deterministic rules**: English code/comments and no inline unit tests in production files, reporting exact `file:line` and source snippets so the AI fixes them cleanly on the first try.
2. **`@invariant` anti-tampering hard lock**:
   - Real-world non-standard implementations are annotated immediately above the code (`// @invariant(real-world): <reason; do not refactor to standard pattern>`), keeping the constraint at peak attention whenever any AI reads that code.
   - Local 0 ms diff + base-file span inspection blocks any edit or deletion of the `@invariant` marker or its protected block unless the user explicitly requested lifting the constraint (unlocked via `--dismiss`).
3. **Privacy isolation (`local_only_paths` & `[[scopes]]`)**: directory prefixes, `~`, `/**`, and symlink-aware globs keep sensitive/private repos 100% local with zero external API traffic.

### Layer 2: Streamlined Background Semantic Layer (Silent `VERIFY` Loop)

1. **Narrowed rule scope**: only checks that static tools cannot verify:
   - `doc_or_spec_contradiction` and `doc_drift_needs_update` (active only when relevant docs exist);
   - `undocumented_workaround_or_deviation` (checks whether newly introduced non-standard workarounds add an inline `@invariant` comment and doc entry);
   - User-defined `[rules.<name>]` (global, scope-level, or folder-level).
2. **Pro-cyclical interaction protocol (returning judgment to the full-context agent)**:
   - On a semantic hit, `dgate` emits a restrained `[dgate] VERIFY` reminder explicitly noting it cannot see conversation history or user intent: fix genuinely missed docs/annotations silently, or silently run `dgate --dismiss <hash> --reason "..."` when a change was explicitly requested or is a false positive—never blindly rewrite working code.
   - As main models get stronger, their self-verification gets more accurate, turning `dgate` from counter-cyclical friction into pro-cyclical synergy.
3. **Deferred future extensions (intentionally kept out of the core binary for now)**:
   - Optional Two-Stage `pre-push` check (fast classifier screen + structured evidence generator only on high-risk hits).
   - Optional user-intent injection on hooks that expose the last user prompt.

---

## 4. Before vs. After

| Dimension | Original `dgate` | Refactored `dgate` |
| :--- | :--- | :--- |
| **Positioning** | All-purpose lightweight code reviewer | Cross-agent local deterministic hard lock + silent background memory guard |
| **Rule Engine** | All 8 built-in rules run probabilistically in the cloud | Deterministic rules + `@invariant` run locally (0 ms, exact `file:line`); cloud keeps only doc drift, workaround recording, and custom rules |
| **Relationship with Strong Models** | Context-blind referee hard-blocking without evidence (counter-cyclical) | Zero-false-positive local locks; semantic layer asks full-context AI to self-verify and supports silent `--dismiss` (pro-cyclical) |
| **Human Interruption** | Gray-zone `0.45 ~ 0.75` popups asking humans to pick `1/2/3` | Zero human-facing review popups; discipline issues resolve silently in the background |
| **Privacy Boundary** | All repos uploaded diffs by default | `local_only_paths` & `[[scopes]]` keep private repos 100% local; zero-code-snippet global audit log (`dgate log`) |
