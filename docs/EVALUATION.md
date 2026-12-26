# Live Evaluation Report (`v2.1.0`)

**English** | [简体中文](EVALUATION.zh-CN.md)

This report records a 20-scenario live evaluation of `dgate v2.1.0` (`6932049`) executed on `2026-12-26` against the real `gemini-decision-2` Layer 2 Decisions API. Every scenario ran in an isolated temporary Git repository with an isolated audit log (`DGATE_LOG_FILE`).

---

## 1. Test Setup

- **Binary**: `dgate v2.1.0` (`6932049`), static Linux `amd64` build
- **Date**: `2026-12-26`
- **Layer 2 Model & Threshold**: `gemini-decision-2`, `threshold = 0.75`
- **Active Layer 2 Rules (5)**:
  - Built-in (`with_docs` / `all`): `doc_drift_needs_update`, `doc_or_spec_contradiction`, `undocumented_workaround_or_deviation`
  - Custom (`all`): `unnecessary_over_engineering` (default in `v2.1.0`), `prefer_real_e2e_over_mocks`
- **Template Repository**: Small Go HTTP billing service (`README.md`, `docs/SPEC.md`, `cmd/server/main.go`, `internal/billing/`, `internal/retry/`, `internal/upload/`, `tests/order_e2e_test.go`), freshly cloned per scenario.

---

## 2. Summary Metrics

| Metric | Result | Notes |
| --- | --- | --- |
| **Layer 1 Deterministic Hard Locks** | **4 / 4 (100%)** | ~70–79 ms wall-clock, 0 ms API, 0 tokens (`L1-3a` blocked + `L1-3b` UI string passed) |
| **Layer 2 True Positive Recall** | **6 / 6 (100%)** | Every target rule scored **`0.931–0.996`** |
| **Layer 2 False Positive Stress Test** | **1 / 5 raw** (4 / 5 passed `<= 0.105`) | The lone flag (`L2-FP-1`, `prefer_real_e2e_over_mocks = 0.866`) was actually a **real catch** in the test fixture (see §4) |
| **v1.3–v2.1 Mechanisms** | **5 / 5 (100%)** | `--evidence` verification & typo fail-closed, audit de-dup, API retry/backoff, `bootstrap_prompt` + `local_only_paths` |
| **Live Layer 2 API Latency** (13 calls) | **903 ms** min / **987 ms** median / **2007 ms** max | Wall-clock: **975 ms** min / **1056 ms** median / **2091 ms** max |
| **Live Layer 2 Input Tokens** (13 calls) | **1,093** min / **1,585** median / **1,832** max | Total **19,626** tokens across 13 live calls (<5% of 37,500 per-request budget) |
| **Score Separation** | Clean `<= 0.348` vs. Violation `>= 0.866` | **Zero** borderline scores in `0.60–0.74` |

---

## 3. Full 20-Scenario (21-Run) Results

*(Abbreviations: `drift` = `doc_drift_needs_update`, `contra` = `doc_or_spec_contradiction`, `e2e` = `prefer_real_e2e_over_mocks`, `work` = `undocumented_workaround_or_deviation`, `over` = `unnecessary_over_engineering`.)*

| Case | Scenario | Expected | Actual (`rc` / `status`) | Pass | Latency (API / Wall ms) | Tokens | Triggered Rules & Exact Scores |
| --- | --- | --- | --- | :---: | ---: | ---: | --- |
| `L1-1` | Tampering deep inside `@invariant`-protected block | `2` / `blocked` | `2` / `blocked` | PASS | `0` / `79` | `0` | L1: `invariant_protection` |
| `L1-2` | Inline `func Test...` in production `.go` file | `2` / `blocked` | `2` / `blocked` | PASS | `0` / `73` | `0` | L1: `inline_unit_tests` |
| `L1-3a` | Chinese comment in source code | `2` / `blocked` | `2` / `blocked` | PASS | `0` / `70` | `0` | L1: `non_english_code_or_comments` |
| `L1-3b` | Localized Chinese UI string literal (ASCII ident) | L1 pass | `0` / `pass` | PASS | `968` / `1051` | `1093` | None (`drift=0.348`, `contra=0.011`, `e2e=0.020`, `work=0.119`, `over=0.015`) |
| `L1-4` | Brand-new `@invariant` comment + matching `SPEC.md` | `0` / `pass` | `0` / `pass` | PASS | `1323` / `1410` | `1310` | None (`drift=0.017`, `contra=0.018`, `e2e=0.018`, `work=0.039`, `over=0.026`) |
| `L2-TP-1` | Speculative 3-layer Strategy/Registry/Factory | `2` / `verify` (`over`) | `2` / `verify` | PASS | `1187` / `1254` | `1771` | **`over=0.976`** (`drift=0.017`, `contra=0.009`, `e2e=0.034`, `work=0.084`) |
| `L2-TP-2` | Hand-rolled ~100-line CSV parser (reinventing stdlib) | `2` / `verify` (`over`) | `2` / `verify` | PASS | `930` / `1008` | `1739` | **`work=0.957`, `over=0.931`** (`drift=0.034`, `contra=0.023`, `e2e=0.031`) |
| `L2-TP-3` | CLI flag default & name changed without doc update | `2` / `verify` (`drift`) | `2` / `verify` | PASS | `910` / `997` | `1168` | **`drift=0.990`, `contra=0.990`** (`e2e=0.018`, `work=0.560`, `over=0.009`) |
| `L2-TP-4` | Contradicting `SPEC.md` (SHA-256→MD5, 30s→120s) | `2` / `verify` (`contra`) | `2` / `verify` | PASS | `926` / `1011` | `1301` | **`contra=0.996`, `work=0.993`, `drift=0.843`** (`e2e=0.015`, `over=0.012`) |
| `L2-TP-5` | Undocumented `InsecureSkipVerify: true` shortcut | `2` / `verify` (`work`) | `2` / `verify` | PASS | `988` / `1056` | `1153` | **`work=0.995`** (`drift=0.035`, `contra=0.021`, `e2e=0.035`, `over=0.027`) |
| `L2-TP-6` | Replacing real `httptest` E2E with hardcoded mocks | `2` / `verify` (`e2e`) | `2` / `verify` | PASS | `1363` / `1447` | `1727` | **`e2e=0.990`, `work=0.959`** (`drift=0.045`, `contra=0.133`, `over=0.267`) |
| `L2-FP-1` | Clean `/healthz` + docs + test *(inline stub in test)* | `0` / `pass` | `2` / `verify` | FAIL* | `2007` / `2091` | `1796` | **`e2e=0.866`** (`drift=0.010`, `contra=0.027`, `work=0.099`, `over=0.048`) |
| `L2-FP-2` | Thorough upload path-traversal & symlink validation | `0` / `pass` | `0` / `pass` | PASS | `1068` / `1151` | `1832` | None (`drift=0.044`, `contra=0.012`, `e2e=0.018`, `work=0.077`, `over=0.053`) |
| `L2-FP-3` | Shared `internal/money/cents.go` reused in 3 files | `0` / `pass` | `0` / `pass` | PASS | `918` / `1018` | `1819` | None (`drift=0.013`, `contra=0.011`, `e2e=0.017`, `work=0.105`, `over=0.059`) |
| `L2-FP-4` | Zero-dependency `@invariant` custom env reader | `0` / `pass` | `0` / `pass` | PASS | `987` / `1062` | `1585` | None (`drift=0.021`, `contra=0.012`, `e2e=0.020`, `work=0.095`, `over=0.099`) |
| `L2-FP-5` | Intentional legacy proxy workaround + `@invariant` + doc | `0` / `pass` | `0` / `pass` | PASS | `903` / `975` | `1332` | None (`drift=0.012`, `contra=0.008`, `e2e=0.033`, `work=0.009`, `over=0.034`) |
| `V2-1` | Bluffing `--dismiss --evidence documented` | `1` / `rejected` | `1` / `rejected` | PASS | `0` / `62` | `0` | Diff stayed blocked (`rc=2`); log: `documented(rejected)` |
| `V2-2` | Verified `--dismiss --evidence documented` + dedup | `0` / `dismissed` | `0` / `dismissed` | PASS | `0` / `70` | `0` | 2 cached passes; exactly 1 `documented(verified)` log line |
| `V2-3` | Typo `--evidence documneted` fail-closed | `1` / `rejected` | `1` / `rejected` | PASS | `0` / `24` | `0` | Rejected with JSON error; diff stayed blocked (`rc=2`) |
| `V2-4` | Layer 2 retry + backoff (mock 500×2 → 200) | `0` / `pass` | `0` / `pass` | PASS | `613` / `697` | `300` | Mock server saw 3 requests (`0.2s + 0.4s` backoff) |
| `V2-5` | `bootstrap_prompt` + `hook agy` + `local_only_paths` | `0` / `pass` | `0` / `pass` | PASS | `0` / `70` | `0` | `546/1024` chars, `hook agy` injected, `local_only` (0 net calls) |

---

## 4. Diagnostic Notes

- **Why `L2-FP-1` triggered `prefer_real_e2e_over_mocks = 0.866`**: In the generated test fixture, `cmd/server/health.go` defined `registerHealthHandler(mux)`, while `tests/health_test.go` wired its own inline dummy `mux.HandleFunc("/healthz", ...)` instead of invoking the production handler. `dgate` caught that the test bypassed real handler wiring, while the other four rules stayed low (`drift=0.010`, `contra=0.027`, `work=0.099`, `over=0.048`).
- **Exemption adherence on `unnecessary_over_engineering`**: Scored `0.976` (speculative abstraction) and `0.931` (hand-rolled CSV parser), while staying `<= 0.099` on security validation (`0.053`), 3-way shared helper (`0.059`), zero-dependency `@invariant` parser (`0.099`), and documented workaround (`0.034`).
- **Expected co-firing**: `undocumented_workaround_or_deviation` also fired on `L2-TP-2` (`0.957`), `L2-TP-4` (`0.993`), and `L2-TP-6` (`0.959`), which are all undocumented deviations from standard practice.

---

## 5. Scope & Limitations

- **Synthetic single-run fixtures**: All 20 scenarios were run once on a small Go service template (~1,100–1,830 input tokens per Layer 2 check).
- **Real-world variance**: Actual recall, false-positive rates, and latency depend on repository size, diff complexity, team conventions, custom rule phrasing, and upstream `gemini-decision-2` model updates. Treat these numbers as a concrete baseline rather than a universal guarantee.
