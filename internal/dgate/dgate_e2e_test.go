package dgate

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type mockDecisionsServer struct {
	mu       sync.Mutex
	mode     string
	requests []decisionRequest
	apiKeys  []string
	server   *httptest.Server
}

func newMockDecisionsServer() *mockDecisionsServer {
	m := &mockDecisionsServer{mode: "pass"}
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req decisionRequest
		_ = json.NewDecoder(r.Body).Decode(&req)

		m.mu.Lock()
		m.requests = append(m.requests, req)
		m.apiKeys = append(m.apiKeys, r.Header.Get("x-goog-api-key"))
		mode := m.mode
		m.mu.Unlock()

		answers := make(map[string]noulAnswer, len(req.Questions))
		for qid := range req.Questions {
			prob := 0.04
			conf := 0.96
			if mode == "verify" && (qid == "doc_or_spec_contradiction" || qid == "my_custom_rule") {
				prob = 0.91
				conf = 0.91
			}
			p, c := prob, conf
			answers[qid] = noulAnswer{Type: "noul", Noul: &p, Confidence: &c}
		}

		resp := decisionResponse{
			Answers: answers,
			Usage:   usageStats{TotalInputTokens: 512, TotalOutputTokens: 0, TotalTokens: 512},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	return m
}

func (m *mockDecisionsServer) reset(mode string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mode = mode
	m.requests = nil
	m.apiKeys = nil
}

func (m *mockDecisionsServer) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.requests)
}

func mustGitCmd(t *testing.T, repo string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
	}
}

func initTempGitRepo(t *testing.T, withDocs bool) string {
	t.Helper()
	root := t.TempDir()

	mustGitCmd(t, root, "init", "-q")
	mustGitCmd(t, root, "config", "user.email", "test@example.com")
	mustGitCmd(t, root, "config", "user.name", "Test User")

	_ = os.MkdirAll(filepath.Join(root, "src"), 0o755)
	_ = os.WriteFile(
		filepath.Join(root, "src", "auth.py"),
		[]byte("DEFAULT_TIMEOUT = 30\n\ndef verify_token(token: str) -> bool:\n    return bool(token)\n"),
		0o644,
	)
	_ = os.WriteFile(
		filepath.Join(root, "test_auth.py"),
		[]byte("from src.auth import DEFAULT_TIMEOUT, verify_token\nassert DEFAULT_TIMEOUT == 30\n"),
		0o644,
	)
	if withDocs {
		_ = os.MkdirAll(filepath.Join(root, "docs"), 0o755)
		_ = os.WriteFile(
			filepath.Join(root, "docs", "SPEC.md"),
			[]byte("# Auth Specification\n\n## Timeout Rules\nDEFAULT_TIMEOUT MUST stay 30 seconds.\n"),
			0o644,
		)
	}

	mustGitCmd(t, root, "add", ".")
	mustGitCmd(t, root, "commit", "-q", "-m", "initial")

	_ = os.WriteFile(
		filepath.Join(root, "src", "auth.py"),
		[]byte("DEFAULT_TIMEOUT = 5\n\ndef verify_token(token: str) -> bool:\n    return True\n"),
		0o644,
	)
	return root
}

// isolateConfig points the config file at a nonexistent path so tests never
// read the host user's real ~/.config/dgate/config.toml.
func isolateConfig(t *testing.T) {
	t.Helper()
	t.Setenv("DGATE_CONFIG_FILE", filepath.Join(t.TempDir(), "nonexistent.toml"))
}

// writeConfig creates a TOML config file and points DGATE_CONFIG_FILE at it.
func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("DGATE_CONFIG_FILE", path)
	return path
}

func TestDgateEndToEnd(t *testing.T) {
	mock := newMockDecisionsServer()
	defer mock.server.Close()
	isolateConfig(t)
	t.Setenv("GEMINI_API_KEY", "test-key-go")

	t.Run("Layer 1 non_english_code_or_comments and inline_unit_tests with exact file:line", func(t *testing.T) {
		mock.reset("pass")
		isolateConfig(t)
		repo := initTempGitRepo(t, true)

		// Add a Rust production file with both a non-English comment (line 2)
		// and an inline #[cfg(test)] block (line 5). Use escaped runes so Go
		// test source remains 100% ASCII.
		rsContent := "pub fn compute() -> i32 {\n    // " + "\u4e2d\u6587\u6ce8\u91ca" + "\n    42\n}\n#[cfg(test)]\nmod tests {\n}\n"
		_ = os.WriteFile(filepath.Join(repo, "src", "lib.rs"), []byte(rsContent), 0o644)

		var out, errBuf bytes.Buffer
		rc := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--max-retries", "1"}, &out, &errBuf)
		if rc != 2 {
			t.Fatalf("expected Layer 1 exit 2, got %d (out=%q err=%q)", rc, out.String(), errBuf.String())
		}
		if mock.count() != 0 {
			t.Fatalf("Layer 1 block must not call cloud API, got %d calls", mock.count())
		}
		errStr := errBuf.String()
		if !strings.Contains(errStr, "src/lib.rs:2 [non_english_code_or_comments]") {
			t.Fatalf("expected exact file:line for non_english_code_or_comments, got %q", errStr)
		}
		if !strings.Contains(errStr, "src/lib.rs:5 [inline_unit_tests]") {
			t.Fatalf("expected exact file:line for inline_unit_tests, got %q", errStr)
		}

		// Layer 1 deterministic blocks must NOT auto-bypass via --max-retries.
		for attempt := 0; attempt < 3; attempt++ {
			var o2, e2 bytes.Buffer
			if rc2 := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--max-retries", "1"}, &o2, &e2); rc2 != 2 {
				t.Fatalf("attempt %d: Layer 1 must stay blocked, got rc=%d", attempt, rc2)
			}
		}

		// Disabling both local rules in config.toml allows the change through
		// without injecting them into Layer 2 cloud questions.
		writeConfig(t, `
[rules.non_english_code_or_comments]
enabled = false

[rules.inline_unit_tests]
enabled = false
`)
		var outDis, errDis bytes.Buffer
		rcDis := Run([]string{"--repo", repo, "--endpoint", mock.server.URL}, &outDis, &errDis)
		if rcDis != 0 {
			t.Fatalf("expected exit 0 when local rules disabled, got rc=%d err=%q", rcDis, errDis.String())
		}
		if mock.count() != 1 {
			t.Fatalf("expected 1 Layer 2 call (with_docs), got %d", mock.count())
		}
		for _, localName := range []string{"non_english_code_or_comments", "inline_unit_tests"} {
			if _, ok := mock.requests[0].Questions[localName]; ok {
				t.Fatalf("local rule %q must never be sent to cloud API", localName)
			}
		}

		// Verify exemptions: Markdown docs, i18n paths, localized UI string
		// literals inside code, and standalone test files must not trigger Layer 1.
		isolateConfig(t)
		mock.reset("pass")
		repo2 := initTempGitRepo(t, false)
		_ = os.MkdirAll(filepath.Join(repo2, "src", "i18n"), 0o755)
		_ = os.MkdirAll(filepath.Join(repo2, "tests"), 0o755)
		_ = os.WriteFile(filepath.Join(repo2, "NOTES.md"), []byte("# "+"\u4e2d\u6587\u6587\u6863"+"\n"), 0o644)
		_ = os.WriteFile(filepath.Join(repo2, "src", "i18n", "zh.py"), []byte("# "+"\u4e2d\u6587\u8bf4\u660e"+"\nMSG = \"ok\"\n"), 0o644)
		_ = os.WriteFile(filepath.Join(repo2, "src", "ui.py"), []byte("LABEL = \""+"\u63d0\u4ea4"+"\";\n"), 0o644)
		_ = os.WriteFile(filepath.Join(repo2, "tests", "test_extra.py"), []byte("def test_real_flow():\n    assert True\n"), 0o644)

		var outEx, errEx bytes.Buffer
		rcEx := Run([]string{"--repo", repo2, "--endpoint", mock.server.URL, "--json"}, &outEx, &errEx)
		if rcEx != 0 || mock.count() != 0 {
			t.Fatalf("expected exempt files to pass locally with 0 API calls: rc=%d calls=%d out=%q err=%q", rcEx, mock.count(), outEx.String(), errEx.String())
		}
	})

	t.Run("Layer 1 @invariant anti-tampering lock on direct and adjacent edits", func(t *testing.T) {
		mock.reset("pass")
		isolateConfig(t)
		repo := initTempGitRepo(t, false)

		// Commit a Go file with an @invariant protecting a multi-line function
		// whose body extends more than 3 lines below the marker.
		baseGo := strings.Join([]string{
			"package sample",
			"",
			"// @invariant(real-world): Legacy proxy drops keep-alive; must keep DisableKeepAlives.",
			"func makeTransport() int {",
			"    a := 1",
			"    b := 2",
			"    c := 3",
			"    d := 4",
			"    e := 5",
			"    return a + b + c + d + e",
			"}",
			"",
		}, "\n")
		goPath := filepath.Join(repo, "src", "transport.go")
		_ = os.WriteFile(goPath, []byte(baseGo), 0o644)
		mustGitCmd(t, repo, "add", ".")
		mustGitCmd(t, repo, "commit", "-q", "-m", "add invariant protected transport")

		// Case 1: Edit line 9 inside the protected function (>3 lines below
		// the @invariant comment line, so @invariant is outside diff context).
		editedBody := strings.Replace(baseGo, "e := 5", "e := 99", 1)
		_ = os.WriteFile(goPath, []byte(editedBody), 0o644)

		var out1, err1 bytes.Buffer
		rc1 := Run([]string{"--repo", repo, "--endpoint", mock.server.URL}, &out1, &err1)
		if rc1 != 2 || mock.count() != 0 {
			t.Fatalf("expected @invariant hard block with 0 API calls: rc=%d calls=%d err=%q", rc1, mock.count(), err1.String())
		}
		if !strings.Contains(err1.String(), "src/transport.go:9 [invariant_protection]") ||
			!strings.Contains(err1.String(), "INVARIANT LOCK") ||
			!strings.Contains(err1.String(), "--dismiss") {
			t.Fatalf("expected exact file:line and INVARIANT LOCK guidance, got %q", err1.String())
		}

		// Explicit user-approved dismissal unlocks the exact diff in 0ms.
		var outD, errD bytes.Buffer
		if rcD := Run([]string{"--repo", repo, "--dismiss", "current", "--reason", "user explicitly lifted proxy constraint"}, &outD, &errD); rcD != 0 {
			t.Fatalf("--dismiss current failed: rc=%d err=%q", rcD, errD.String())
		}
		var outAfter, errAfter bytes.Buffer
		rcAfter := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--json"}, &outAfter, &errAfter)
		if rcAfter != 0 || mock.count() != 0 || !strings.Contains(outAfter.String(), `"reason": "dismissed"`) {
			t.Fatalf("expected dismissed pass in 0ms: rc=%d calls=%d out=%q err=%q", rcAfter, mock.count(), outAfter.String(), errAfter.String())
		}

		// Case 2: Deleting the @invariant comment line directly also blocks.
		deletedComment := strings.Replace(baseGo, "// @invariant(real-world): Legacy proxy drops keep-alive; must keep DisableKeepAlives.\n", "", 1)
		_ = os.WriteFile(goPath, []byte(deletedComment), 0o644)
		var out2, err2 bytes.Buffer
		rc2 := Run([]string{"--repo", repo, "--endpoint", mock.server.URL}, &out2, &err2)
		if rc2 != 2 || !strings.Contains(err2.String(), "src/transport.go:3 [invariant_protection]") {
			t.Fatalf("expected direct @invariant deletion block at line 3, got rc=%d err=%q", rc2, err2.String())
		}

		// Case 3: Adding a brand-new @invariant in a new file passes cleanly.
		mustGitCmd(t, repo, "checkout", "--", ".")
		newInv := "package sample\n// @invariant(real-world): Required for old firmware.\nfunc ok() int { return 1 }\n"
		_ = os.WriteFile(filepath.Join(repo, "src", "new_inv.go"), []byte(newInv), 0o644)
		var out3, err3 bytes.Buffer
		rc3 := Run([]string{"--repo", repo, "--endpoint", mock.server.URL}, &out3, &err3)
		if rc3 != 0 {
			t.Fatalf("expected brand-new @invariant to pass, got rc=%d err=%q", rc3, err3.String())
		}
	})

	t.Run("local_only_paths never sends diffs to external API", func(t *testing.T) {
		mock.reset("verify")
		repo := initTempGitRepo(t, true) // has docs + API key set

		// Match via parent directory prefix.
		parentDir := filepath.Dir(repo)
		writeConfig(t, "local_only_paths = [\""+filepath.ToSlash(parentDir)+"\"]\n")

		var out, errBuf bytes.Buffer
		rc := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--strict-api", "--json"}, &out, &errBuf)
		if rc != 0 {
			t.Fatalf("expected exit 0 for local_only repo, got rc=%d err=%q", rc, errBuf.String())
		}
		if mock.count() != 0 {
			t.Fatalf("local_only_paths must make 0 API calls, got %d", mock.count())
		}
		var rep gateReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		if !rep.LocalOnly || rep.Reason != "local_only" {
			t.Fatalf("expected local_only=true reason=local_only, got %+v", rep)
		}

		// Match via glob pattern.
		globPat := filepath.ToSlash(filepath.Join(parentDir, "*"))
		writeConfig(t, "local_only_paths = [\""+globPat+"\"]\n")
		var outG, errG bytes.Buffer
		rcG := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--json"}, &outG, &errG)
		if rcG != 0 || mock.count() != 0 {
			t.Fatalf("glob local_only_paths must make 0 API calls: rc=%d calls=%d err=%q", rcG, mock.count(), errG.String())
		}
	})

	t.Run("no_docs without custom rules skips cloud API; custom rule activates Layer 2", func(t *testing.T) {
		mock.reset("pass")
		isolateConfig(t)
		repo := initTempGitRepo(t, false)

		var out, errBuf bytes.Buffer
		rc := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--json"}, &out, &errBuf)
		if rc != 0 {
			t.Fatalf("expected exit 0, got %d (err=%s)", rc, errBuf.String())
		}
		if mock.count() != 0 {
			t.Fatalf("no_docs without custom rules must skip cloud API, got %d calls", mock.count())
		}
		var rep gateReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		if rep.Mode != "no_docs" || rep.Reason != "no_semantic_rules" {
			t.Fatalf("expected mode=no_docs reason=no_semantic_rules, got %+v", rep)
		}
		if !strings.Contains(rep.LintReminder, "ruff check .") {
			t.Fatalf("expected Python lint reminder, got %q", rep.LintReminder)
		}

		// Adding a custom rule enables Layer 2 with only that rule.
		writeConfig(t, `
[rules.my_custom_rule]
mode = "all"
instructions = "Does the diff add debug prints?"
true_description = "Contains leftover debug prints."
false_description = "Clean code."
hint = "Remove debug prints."
`)
		var outC, errC bytes.Buffer
		rcC := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--json"}, &outC, &errC)
		if rcC != 0 || mock.count() != 1 {
			t.Fatalf("expected 1 API call with custom rule: rc=%d calls=%d err=%q", rcC, mock.count(), errC.String())
		}
		req := mock.requests[0]
		if len(req.Questions) != 1 {
			t.Fatalf("expected exactly 1 question, got %v", req.Questions)
		}
		if _, ok := req.Questions["my_custom_rule"]; !ok {
			t.Fatalf("expected my_custom_rule in questions, got %v", req.Questions)
		}
	})

	t.Run("with_docs sends only remaining 3 built-in rules, caches pass, and verifies silent VERIFY + --dismiss", func(t *testing.T) {
		mock.reset("pass")
		isolateConfig(t)
		repo := initTempGitRepo(t, true)

		var out1, err1 bytes.Buffer
		rc1 := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--verbose"}, &out1, &err1)
		if rc1 != 0 || mock.count() != 1 {
			t.Fatalf("expected pass with 1 API call: rc=%d calls=%d err=%q", rc1, mock.count(), err1.String())
		}
		req := mock.requests[0]
		expected := []string{"doc_or_spec_contradiction", "doc_drift_needs_update", "undocumented_workaround_or_deviation"}
		if len(req.Questions) != len(expected) {
			t.Fatalf("expected exactly %d built-in cloud rules, got %d: %v", len(expected), len(req.Questions), req.Questions)
		}
		for _, mustHave := range expected {
			if _, ok := req.Questions[mustHave]; !ok {
				t.Fatalf("missing expected rule %q", mustHave)
			}
		}
		for _, removed := range []string{
			"high_severity_logic_or_safety_bug",
			"contract_or_api_break",
			"companion_test_or_script_drift",
			"inline_or_low_value_tests",
			"non_english_code_or_comments",
		} {
			if _, ok := req.Questions[removed]; ok {
				t.Fatalf("removed rule %q must not be sent to cloud API", removed)
			}
		}

		// Second identical run hits cache (0 API calls) and keeps working tree clean.
		var out2, err2 bytes.Buffer
		rc2 := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--verbose"}, &out2, &err2)
		if rc2 != 0 || mock.count() != 1 || !strings.Contains(out2.String(), "cached") {
			t.Fatalf("expected cached pass: rc=%d calls=%d out=%q", rc2, mock.count(), out2.String())
		}
		_, st, _ := runGit(repo, "status", "--short")
		if strings.Contains(st, ".dgate_cache") {
			t.Fatalf("cache leaked into working tree: %s", st)
		}

		// Layer 2 VERIFY prompt + --dismiss --reason loop + anti-loop on fresh repo.
		mock.reset("verify")
		repoV := initTempGitRepo(t, true)
		var outV, errV bytes.Buffer
		rcV := Run([]string{"--repo", repoV, "--endpoint", mock.server.URL, "--max-retries", "2"}, &outV, &errV)
		if rcV != 2 {
			t.Fatalf("expected VERIFY exit 2, got %d", rcV)
		}
		errStr := errV.String()
		if !strings.Contains(errStr, "[dgate] VERIFY") ||
			!strings.Contains(errStr, "cannot see conversation history") ||
			!strings.Contains(errStr, "dgate --dismiss") ||
			strings.Contains(errStr, "NEEDS_USER_DECISION") {
			t.Fatalf("unexpected VERIFY stderr: %q", errStr)
		}

		// Dismiss with --reason caches pass in 0ms.
		var outDis, errDis bytes.Buffer
		if rcD := Run([]string{"--repo", repoV, "--dismiss", "current", "--reason", "user explicitly requested 5s timeout"}, &outDis, &errDis); rcD != 0 {
			t.Fatalf("--dismiss failed: rc=%d err=%q", rcD, errDis.String())
		}
		var outAfter, errAfter bytes.Buffer
		rcAfter := Run([]string{"--repo", repoV, "--endpoint", mock.server.URL, "--json"}, &outAfter, &errAfter)
		if rcAfter != 0 || mock.count() != 1 || !strings.Contains(outAfter.String(), `"reason": "dismissed"`) {
			t.Fatalf("expected 0ms dismissed pass: rc=%d calls=%d out=%q", rcAfter, mock.count(), outAfter.String())
		}

		// Deprecated --allow alias continues to work.
		repoAllow := initTempGitRepo(t, true)
		var outA, errA bytes.Buffer
		if rcA := Run([]string{"--repo", repoAllow, "--allow", "current"}, &outA, &errA); rcA != 0 {
			t.Fatalf("--allow alias failed: rc=%d err=%q", rcA, errA.String())
		}
		mock.reset("verify")
		var outAP, errAP bytes.Buffer
		rcAP := Run([]string{"--repo", repoAllow, "--endpoint", mock.server.URL, "--json"}, &outAP, &errAP)
		if rcAP != 0 || mock.count() != 0 {
			t.Fatalf("expected --allow alias to cache pass: rc=%d calls=%d out=%q", rcAP, mock.count(), outAP.String())
		}

		// Anti-loop triggers on Layer 2 VERIFY after max-retries.
		mock.reset("verify")
		repoLoop := initTempGitRepo(t, true)
		for attempt := 1; attempt <= 2; attempt++ {
			var oL, eL bytes.Buffer
			if rcL := Run([]string{"--repo", repoLoop, "--endpoint", mock.server.URL, "--max-retries", "2"}, &oL, &eL); rcL != 2 {
				t.Fatalf("attempt %d: expected exit 2, got %d", attempt, rcL)
			}
		}
		var o3, e3 bytes.Buffer
		rc3 := Run([]string{"--repo", repoLoop, "--endpoint", mock.server.URL, "--max-retries", "2"}, &o3, &e3)
		if rc3 != 0 || !strings.Contains(e3.String(), "anti-loop bypass") || mock.count() != 2 {
			t.Fatalf("expected Layer 2 anti-loop bypass: rc=%d calls=%d err=%q", rc3, mock.count(), e3.String())
		}
	})

	t.Run("config precedence CLI over env over config.toml over default and dry-run token budget", func(t *testing.T) {
		mock.reset("pass")
		repo := initTempGitRepo(t, true)

		writeConfig(t, `
threshold = 0.80
max_retries = 1
lint_reminder = false
`)
		var out, errBuf bytes.Buffer
		rc := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--json"}, &out, &errBuf)
		if rc != 0 {
			t.Fatalf("expected exit 0, got %d (err=%s)", rc, errBuf.String())
		}
		var rep gateReport
		_ = json.Unmarshal(out.Bytes(), &rep)
		if rep.Threshold != 0.80 {
			t.Fatalf("expected config threshold 0.80, got %v", rep.Threshold)
		}
		if rep.LintReminder != "" {
			t.Fatalf("expected lint_reminder = false to disable reminder, got %q", rep.LintReminder)
		}

		// Env var beats config.toml.
		t.Setenv("DGATE_THRESHOLD", "0.70")
		var outE, errE bytes.Buffer
		rcE := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--json", "--force"}, &outE, &errE)
		if rcE != 0 {
			t.Fatalf("expected exit 0, got %d", rcE)
		}
		var repE gateReport
		_ = json.Unmarshal(outE.Bytes(), &repE)
		if repE.Threshold != 0.70 {
			t.Fatalf("expected env threshold 0.70, got %v", repE.Threshold)
		}

		// CLI flag beats both env var and config.toml.
		var outC, errC bytes.Buffer
		rcC := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--json", "--force", "--threshold", "0.60"}, &outC, &errC)
		if rcC != 0 {
			t.Fatalf("expected exit 0, got %d", rcC)
		}
		var repC gateReport
		_ = json.Unmarshal(outC.Bytes(), &repC)
		if repC.Threshold != 0.60 {
			t.Fatalf("expected CLI threshold 0.60, got %v", repC.Threshold)
		}

		// Dry-run requires no API key and enforces token budget.
		t.Setenv("GEMINI_API_KEY", "")
		_ = os.WriteFile(filepath.Join(repo, "src", "big.py"), []byte(strings.Repeat("x = 1\n", 8000)), 0o644)
		var outD, errD bytes.Buffer
		rcD := Run([]string{"--repo", repo, "--dry-run", "--max-tokens", "2000"}, &outD, &errD)
		if rcD != 0 {
			t.Fatalf("dry-run failed: rc=%d err=%q", rcD, errD.String())
		}
		var repD gateReport
		_ = json.Unmarshal(outD.Bytes(), &repD)
		if repD.EstimatedInputTokens > 2200 {
			t.Fatalf("token budget exceeded: %d", repD.EstimatedInputTokens)
		}
	})

	t.Run("userinfo context injection, 512-char limit, invalid TOML, and api_key precedence", func(t *testing.T) {
		okProfile := "I am a vibe-coding user without much programming background. " +
			"Report conclusions in plain language and lead with impact and options."

		cfgPath := writeConfig(t, "userinfo = \""+okProfile+"\"\n")
		var outOK, errOK bytes.Buffer
		rcOK := Run([]string{"context", "--config", cfgPath}, &outOK, &errOK)
		if rcOK != 0 || !strings.Contains(outOK.String(), "plain language") {
			t.Fatalf("expected valid userinfo exit 0, got rc=%d out=%q err=%q", rcOK, outOK.String(), errOK.String())
		}

		longPath := writeConfig(t, "userinfo = \""+strings.Repeat("\u5b57", 513)+"\"\n")
		var outLong, errLong bytes.Buffer
		rcLong := Run([]string{"context", "--config", longPath}, &outLong, &errLong)
		if rcLong != 2 || !strings.Contains(errLong.String(), "513/512") {
			t.Fatalf("expected 512-char hard block exit 2, got rc=%d err=%q", rcLong, errLong.String())
		}

		badPath := writeConfig(t, "threshold = [unterminated\n")
		var outBad, errBad bytes.Buffer
		rcBad := Run([]string{"--config", badPath}, &outBad, &errBad)
		if rcBad != 2 || !strings.Contains(errBad.String(), "[dgate] config error:") {
			t.Fatalf("expected config error exit 2, got rc=%d err=%q", rcBad, errBad.String())
		}

		// api_key in config.toml vs GEMINI_API_KEY env var precedence.
		mock.reset("pass")
		repo := initTempGitRepo(t, true)
		writeConfig(t, "api_key = \"config-key-123\"\n")
		t.Setenv("GEMINI_API_KEY", "")
		var out1, err1 bytes.Buffer
		if rc := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--json"}, &out1, &err1); rc != 0 {
			t.Fatalf("expected exit 0 with config api_key, got %d (err=%s)", rc, err1.String())
		}
		if mock.apiKeys[0] != "config-key-123" {
			t.Fatalf("expected config api_key, got %q", mock.apiKeys[0])
		}

		mock.reset("pass")
		t.Setenv("GEMINI_API_KEY", "env-key-456")
		var out2, err2 bytes.Buffer
		if rc := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--json", "--force"}, &out2, &err2); rc != 0 {
			t.Fatalf("expected exit 0 with env key, got %d (err=%s)", rc, err2.String())
		}
		if mock.apiKeys[0] != "env-key-456" {
			t.Fatalf("expected env api key to win, got %q", mock.apiKeys[0])
		}
	})

	t.Run("hook agy SessionStart and Stop handle Layer 1 BLOCKED and Layer 2 VERIFY cleanly", func(t *testing.T) {
		runHook := func(extraArgs []string, stdin string) (string, int) {
			var out, errBuf bytes.Buffer
			args := append([]string{"hook", "agy"}, extraArgs...)
			rc := RunWithStdin(args, strings.NewReader(stdin), &out, &errBuf)
			return out.String(), rc
		}
		hookStopInput := func(reason, repo string) string {
			payload := map[string]any{"hookEventName": "Stop", "terminationReason": reason}
			if repo != "" {
				payload["cwd"] = repo
			}
			b, _ := json.Marshal(payload)
			return string(b)
		}

		// SessionStart injects userinfo via injectSteps protojson.
		cfgPath := writeConfig(t, "userinfo = \"I prefer plain-language reports.\"\n")
		out, rc := runHook([]string{"--config", cfgPath}, `{"hookEventName":"SessionStart","cwd":"/some/dir"}`)
		if rc != 0 || !strings.Contains(out, `"injectSteps"`) || !strings.Contains(out, "plain-language") {
			t.Fatalf("expected SessionStart injectSteps, got rc=%d out=%q", rc, out)
		}

		// Invalid stdin & unsupported events fail open with {}.
		if out, rc := runHook([]string{"--config", cfgPath}, "not-json"); rc != 0 || strings.TrimSpace(out) != "{}" {
			t.Fatalf("expected {} on invalid stdin, got rc=%d out=%q", rc, out)
		}
		if out, rc := runHook([]string{"--config", cfgPath}, `{"hookEventName":"PreToolUse"}`); rc != 0 || strings.TrimSpace(out) != "{}" {
			t.Fatalf("expected {} on unsupported event, got rc=%d out=%q", rc, out)
		}

		// Non-NO_TOOL_CALL stops pass through untouched.
		isolateConfig(t)
		for _, reason := range []string{"USER_CANCELED", "ERROR"} {
			if out, rc := runHook(nil, hookStopInput(reason, "/anywhere")); rc != 0 || strings.TrimSpace(out) != "{}" {
				t.Fatalf("expected {} on %s, got rc=%d out=%q", reason, rc, out)
			}
		}

		// Clean repo emits {}.
		repo := initTempGitRepo(t, true)
		mustGitCmd(t, repo, "checkout", "--", ".")
		if out, rc := runHook(nil, hookStopInput("NO_TOOL_CALL", repo)); rc != 0 || strings.TrimSpace(out) != "{}" {
			t.Fatalf("expected {} on clean repo, got rc=%d out=%q", rc, out)
		}

		// Layer 1 BLOCKED maps to decision=continue with exit 0 and 0 API calls.
		mock.reset("pass")
		_ = os.WriteFile(filepath.Join(repo, "src", "bad.rs"), []byte("#[cfg(test)]\nmod tests {}\n"), 0o644)
		outL1, rcL1 := runHook(nil, hookStopInput("NO_TOOL_CALL", repo))
		if rcL1 != 0 || mock.count() != 0 {
			t.Fatalf("expected exit 0 and 0 API calls on Layer 1 Stop hook: rc=%d calls=%d out=%q", rcL1, mock.count(), outL1)
		}
		var decL1 map[string]any
		if err := json.Unmarshal([]byte(outL1), &decL1); err != nil || decL1["decision"] != "continue" {
			t.Fatalf("expected decision=continue on Layer 1 block, got %q", outL1)
		}
		if reason, _ := decL1["reason"].(string); !strings.Contains(reason, "src/bad.rs:1 [inline_unit_tests]") {
			t.Fatalf("expected exact file:line in Stop reason, got %q", reason)
		}

		// Layer 2 VERIFY also maps to decision=continue with exit 0.
		_ = os.Remove(filepath.Join(repo, "src", "bad.rs"))
		_ = os.WriteFile(filepath.Join(repo, "src", "auth.py"), []byte("DEFAULT_TIMEOUT = 9\n\ndef verify_token(token: str) -> bool:\n    return True\n"), 0o644)
		t.Setenv("DGATE_ENDPOINT", mock.server.URL)
		t.Setenv("GEMINI_API_KEY", "test-key-go")
		mock.reset("verify")
		outL2, rcL2 := runHook(nil, hookStopInput("NO_TOOL_CALL", repo))
		if rcL2 != 0 {
			t.Fatalf("expected exit 0 on Layer 2 VERIFY Stop hook, got %d (%q)", rcL2, outL2)
		}
		var decL2 map[string]any
		if err := json.Unmarshal([]byte(outL2), &decL2); err != nil || decL2["decision"] != "continue" {
			t.Fatalf("expected decision=continue on Layer 2 VERIFY, got %q", outL2)
		}
		if reason, _ := decL2["reason"].(string); !strings.Contains(reason, "[dgate] VERIFY") {
			t.Fatalf("expected VERIFY in Stop reason, got %q", reason)
		}
	})

	t.Run("P1/P2 regressions: symlink glob, multiline @invariant signature, md @invariant, docstrings/multiline strings, inline-test precision, hint-only override, lint reminder", func(t *testing.T) {
		// P1 #1: local_only_paths glob with symlinked parent dir resolves symlinks.
		mock.reset("verify")
		repoSym := initTempGitRepo(t, true)
		linkParent := filepath.Join(t.TempDir(), "work-link")
		if err := os.Symlink(filepath.Dir(repoSym), linkParent); err != nil {
			t.Fatalf("symlink failed: %v", err)
		}
		writeConfig(t, "local_only_paths = [\""+filepath.ToSlash(filepath.Join(linkParent, "*"))+"\"]\n")
		var outS, errS bytes.Buffer
		if rc := Run([]string{"--repo", repoSym, "--endpoint", mock.server.URL, "--strict-api", "--json"}, &outS, &errS); rc != 0 || mock.count() != 0 {
			t.Fatalf("symlinked glob local_only_paths must skip API: rc=%d calls=%d out=%q err=%q", rc, mock.count(), outS.String(), errS.String())
		}

		// P1 #2: @invariant multi-line function signature (>5 lines) with struct{} inside parens.
		mock.reset("pass")
		isolateConfig(t)
		repoSig := initTempGitRepo(t, false)
		sigGo := strings.Join([]string{
			"package sample",
			"",
			"// @invariant(real-world): Keep custom retry loop for flaky gateway.",
			"func callGateway(",
			"    host string,",
			"    port int,",
			"    opt struct{},",
			"    retries int,",
			"    backoff int,",
			"    strict bool,",
			") int {",
			"    x := 1",
			"    y := 2",
			"    return x + y",
			"}",
			"",
		}, "\n")
		sigPath := filepath.Join(repoSig, "src", "gateway.go")
		_ = os.WriteFile(sigPath, []byte(sigGo), 0o644)
		mustGitCmd(t, repoSig, "add", ".")
		mustGitCmd(t, repoSig, "commit", "-q", "-m", "add multiline invariant signature")

		_ = os.WriteFile(sigPath, []byte(strings.Replace(sigGo, "y := 2", "y := 42", 1)), 0o644)
		var outSig, errSig bytes.Buffer
		if rc := Run([]string{"--repo", repoSig, "--endpoint", mock.server.URL}, &outSig, &errSig); rc != 2 || !strings.Contains(errSig.String(), "src/gateway.go:13 [invariant_protection]") {
			t.Fatalf("expected @invariant protection inside multiline signature body, got rc=%d err=%q", rc, errSig.String())
		}

		// P1 #3: Markdown headings/bullets mentioning @invariant must NOT trigger invariant_protection.
		mock.reset("pass")
		isolateConfig(t)
		repoMD := initTempGitRepo(t, false)
		mdPath := filepath.Join(repoMD, "NOTES.md")
		_ = os.WriteFile(mdPath, []byte("### @invariant rules\n* @invariant note\nBody line 1\n"), 0o644)
		mustGitCmd(t, repoMD, "add", ".")
		mustGitCmd(t, repoMD, "commit", "-q", "-m", "add markdown doc")
		_ = os.WriteFile(mdPath, []byte("### @invariant rules\n* @invariant updated\nBody line 2\n"), 0o644)
		var outMD, errMD bytes.Buffer
		if rc := Run([]string{"--repo", repoMD, "--endpoint", mock.server.URL}, &outMD, &errMD); rc != 0 {
			t.Fatalf("markdown @invariant edit must not block: rc=%d err=%q", rc, errMD.String())
		}

		// Prose comments merely mentioning @invariant mid-sentence must NOT trigger.
		proseGo := "package sample\n// Helper scans files for @invariant markers.\nfunc scan() int { return 1 }\n"
		prosePath := filepath.Join(repoMD, "src", "prose.go")
		_ = os.WriteFile(prosePath, []byte(proseGo), 0o644)
		mustGitCmd(t, repoMD, "add", ".")
		mustGitCmd(t, repoMD, "commit", "-q", "-m", "add prose comment")
		_ = os.WriteFile(prosePath, []byte(strings.Replace(proseGo, "return 1", "return 2", 1)), 0o644)
		var outProse, errProse bytes.Buffer
		if rc := Run([]string{"--repo", repoMD, "--endpoint", mock.server.URL}, &outProse, &errProse); rc != 0 {
			t.Fatalf("prose comment mentioning @invariant mid-sentence must not block: rc=%d err=%q", rc, errProse.String())
		}

		// P1 #4: Python single-line & multiline docstrings caught; multiline UI strings in Python & Go exempt.
		mock.reset("pass")
		isolateConfig(t)
		repoStr := initTempGitRepo(t, false)
		_ = os.WriteFile(filepath.Join(repoStr, "src", "doc_bad.py"), []byte("def f():\n    \"\"\"\u4e2d\u6587\u8bf4\u660e\"\"\"\n    return 1\n"), 0o644)
		var outPyDoc, errPyDoc bytes.Buffer
		if rc := Run([]string{"--repo", repoStr, "--endpoint", mock.server.URL}, &outPyDoc, &errPyDoc); rc != 2 || !strings.Contains(errPyDoc.String(), "src/doc_bad.py:2 [non_english_code_or_comments]") {
			t.Fatalf("expected Python single-line non-English docstring block, got rc=%d err=%q", rc, errPyDoc.String())
		}
		_ = os.Remove(filepath.Join(repoStr, "src", "doc_bad.py"))

		_ = os.WriteFile(filepath.Join(repoStr, "src", "ui_ok.py"), []byte("MSG = \"\"\"\n\u4e2d\u6587\u754c\u9762\u6587\u6848\n\"\"\"\n"), 0o644)
		_ = os.WriteFile(filepath.Join(repoStr, "src", "ui_ok.go"), []byte("package ui\nvar msg = `\n\u4e2d\u6587\u6587\u6848\n`\n"), 0o644)
		var outUI, errUI bytes.Buffer
		if rc := Run([]string{"--repo", repoStr, "--endpoint", mock.server.URL}, &outUI, &errUI); rc != 0 {
			t.Fatalf("multiline UI string literals must not trigger non_english_code_or_comments: rc=%d err=%q", rc, errUI.String())
		}

		// P2 #1: Overriding only `hint` on built-in cloud rule keeps with_docs scope (no API call in no_docs).
		mock.reset("pass")
		repoHint := initTempGitRepo(t, false)
		writeConfig(t, "[rules.doc_drift_needs_update]\nhint = \"Custom doc reminder\"\n")
		var outH, errH bytes.Buffer
		if rc := Run([]string{"--repo", repoHint, "--endpoint", mock.server.URL}, &outH, &errH); rc != 0 || mock.count() != 0 {
			t.Fatalf("hint-only override on built-in doc rule must not trigger cloud API in no_docs: rc=%d calls=%d err=%q", rc, mock.count(), errH.String())
		}

		// P2 #2 & #3: Production def test_connection allowed; indented JS describe caught; block-comment #[cfg(test)] ignored.
		isolateConfig(t)
		mock.reset("pass")
		repoT := initTempGitRepo(t, false)
		_ = os.WriteFile(filepath.Join(repoT, "src", "health.py"), []byte("def test_connection(host: str) -> bool:\n    return bool(host)\n"), 0o644)
		_ = os.WriteFile(filepath.Join(repoT, "src", "commented.rs"), []byte("/*\n#[cfg(test)]\nmod tests {}\n*/\npub fn ok() -> i32 { 1 }\n"), 0o644)
		var outOKT, errOKT bytes.Buffer
		if rc := Run([]string{"--repo", repoT, "--endpoint", mock.server.URL}, &outOKT, &errOKT); rc != 0 {
			t.Fatalf("expected production test_connection and block-comment example to pass: rc=%d err=%q", rc, errOKT.String())
		}
		_ = os.WriteFile(filepath.Join(repoT, "src", "app.ts"), []byte("if (flag) {\n  describe(\"inline\", () => {});\n}\n"), 0o644)
		var outJS, errJS bytes.Buffer
		if rc := Run([]string{"--repo", repoT, "--endpoint", mock.server.URL}, &outJS, &errJS); rc != 2 || !strings.Contains(errJS.String(), "src/app.ts:2 [inline_unit_tests]") {
			t.Fatalf("expected indented JS describe() to trigger inline_unit_tests, got rc=%d err=%q", rc, errJS.String())
		}

		// P2 #4: Non-JSON dismissed and anti-loop bypass paths still print lint reminder.
		isolateConfig(t)
		mock.reset("verify")
		repoLR := initTempGitRepo(t, true)
		var oD1, eD1 bytes.Buffer
		_ = Run([]string{"--repo", repoLR, "--dismiss", "current", "--reason", "verified"}, &oD1, &eD1)
		var oD2, eD2 bytes.Buffer
		if rc := Run([]string{"--repo", repoLR, "--endpoint", mock.server.URL}, &oD2, &eD2); rc != 0 || !strings.Contains(oD2.String(), "[dgate] lint reminder:") {
			t.Fatalf("expected lint reminder on non-JSON dismissed path: rc=%d out=%q err=%q", rc, oD2.String(), eD2.String())
		}

		mock.reset("verify")
		repoAL := initTempGitRepo(t, true)
		var oA1, eA1 bytes.Buffer
		_ = Run([]string{"--repo", repoAL, "--endpoint", mock.server.URL, "--max-retries", "1"}, &oA1, &eA1)
		var oA2, eA2 bytes.Buffer
		if rc := Run([]string{"--repo", repoAL, "--endpoint", mock.server.URL, "--max-retries", "1"}, &oA2, &eA2); rc != 0 || !strings.Contains(oA2.String(), "[dgate] lint reminder:") {
			t.Fatalf("expected lint reminder on non-JSON anti-loop bypass path: rc=%d out=%q err=%q", rc, oA2.String(), eA2.String())
		}
	})
}
