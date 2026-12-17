# Core Pain Points (Critically Examined)

> This document records the real, durable pain points that remain after critically evaluating the premise that frontier models and coding agents keep getting stronger—stripping out pseudo-requirements and misaligned goals.  
> Related docs: [`SCOPE_REDUCTION.md`](SCOPE_REDUCTION.md) (scope reduction & evolution) | [`FEATURES.md`](FEATURES.md) (feature inventory & boundaries) | [`DESIGN.md`](DESIGN.md) (architecture & reference).

## Core Premise: Offload the Daily Mental Tax of Supervising AI

For a high-leverage / vibe-coding workflow, there is one overarching goal:

> **Keep human attention on intent and outcomes—not on acting as a full-time supervisor watching whether the AI got lazy, forgot a rule, or silently broke a working constraint.**

At the same time, we must acknowledge one hard boundary: **absolute "zero attention" is impossible**. The realistic ceiling is collapsing attention from **"continuous vigilance on every turn"** down to **"making one deliberate decision or setting one lock when defining a rule or real-world exception, then letting an automated silent loop enforce it thereafter."**

---

## 3 Durable Pain Points That Survive Stronger Models

The following 3 pain points will not naturally disappear just because frontier models advance another generation or two:

### 1. Soft Constraints Inevitably Decay in Long-Horizon Sessions (Discipline Amnesia)

Putting rules in `AGENTS.md`, `CLAUDE.md`, or a global system prompt is fundamentally an **open-loop verbal reminder** subject to four structural limits:

- **Attention decay (recency bias)**: instructions sit at the start of the conversation; by turn 20–30, context is dominated by stack traces, tool outputs, and local code snippets, pushing early rules near zero attention weight.
- **Compaction loss**: when long sessions compact or summarize context, fine-grained engineering rules are usually the first details compressed away.
- **Pretraining priors overpower prompts**: strong habits baked in during pretraining (such as dropping inline unit tests into source files or refactoring toward "textbook patterns") routinely override natural-language reminders in local context.
- **Open-loop without verification**: reminding at session start without checking before completion is always just a soft suggestion.

Typical symptoms: across long or multi-session tasks, the AI forgets to update docs, writes boilerplate/mock-heavy unit tests instead of real verification, or drifts away from established personal engineering contracts.

### 2. Real-World Non-Standard Implementations Lack Tamper Protection

Real engineering is full of non-standard code forced by **network environments, private APIs, legacy dependencies, hardware quirks, or account permissions**—patterns that look "wrong" in textbooks but are required for the system to actually work.

Under AI collaboration, this code faces a two-sided risk:

- **Well-meaning AI regressions**: a fresh AI session reads the "unidiomatic" code, gets pulled by its pretraining prior toward textbook best practices, and "cleans it up"—breaking the real environment.
- **Generic reviewer backlash**: conventional review tools judge against generic industry norms and repeatedly flag these intentional real-world constraints as defects.

Without an inline rationale marker right next to the code and a deterministic anti-tampering lock, real-world workarounds almost inevitably erode across iterations.

### 3. Lack of a Cross-Agent Single-Point Config & Silent Background Enforcement Layer

Switching across Claude Code, Antigravity, Codex CLI, Omnigent, and Git workflows creates two layers of friction:

- **Fragmented configuration**: each client uses different rule file paths, loading hooks, and sub-agent inheritance behavior; maintaining duplicate rules across tools and repositories does not scale.
- **Quality gates charging an "attention tax"**: if an external tool frequently pops up menus showing internal hashes, probability scores, and `1/2/3` choices for a human to adjudicate, it defeats the goal of offloading AI supervision. Pure AI discipline issues belong in a silent background loop (`gate <-> main AI`), surfacing only clean final results to the user.

---

## Critical Boundaries: Pseudo-Pain Points & Misaligned Goals to Exclude

The following problems should **not** be assigned to a lightweight external gate:

- **Using a lightweight diff classifier to catch deep logic bugs or API breaks**: the real moat for functional correctness is **deterministic compilers / type checkers + real E2E tests**, not asking a context-blind classifier to guess whether a diff has a bug.
- **Offloading technical review to humans via gray-zone popups**: pushing uncertain discipline flags to a human with `1/2/3` options re-imposes the exact supervision burden we want to eliminate.
- **Expecting zero-cost mind reading**: the more specific a real-world workaround is, the less any automated system can distinguish "intentional user compromise" from "AI shortcut" without an explicit marker. That first explicit lock cannot be skipped.
- **Replacing healthy session hygiene with an external gate**: context rot from 40–50 turn sessions is solved by timely commits and starting fresh sessions; an external gate only provides deterministic locks and forgetfulness guardrails, not a cure for bloated sessions.
