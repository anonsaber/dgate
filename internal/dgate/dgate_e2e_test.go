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
			if mode == "block" && (qid == "doc_or_spec_contradiction" || qid == "high_severity_logic_or_safety_bug") {
				prob = 0.91
				conf = 0.91
			} else if mode == "ask_user" && qid == "inline_or_low_value_tests" {
				prob = 0.58
				conf = 0.58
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

func initTempGitRepo(t *testing.T, withDocs bool) string {
	t.Helper()
	root := t.TempDir()

	mustGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
	}

	mustGit("init", "-q")
	mustGit("config", "user.email", "test@example.com")
	mustGit("config", "user.name", "Test User")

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

	mustGit("add", ".")
	mustGit("commit", "-q", "-m", "initial")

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

	t.Run("with_docs sends doc questions and caches pass", func(t *testing.T) {
		mock.reset("pass")
		repo := initTempGitRepo(t, true)

		var out1, err1 bytes.Buffer
		rc1 := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--verbose"}, &out1, &err1)
		if rc1 != 0 {
			t.Fatalf("expected exit 0, got %d (stderr=%s)", rc1, err1.String())
		}
		if mock.count() != 1 {
			t.Fatalf("expected 1 API call, got %d", mock.count())
		}
		if mock.apiKeys[0] != "test-key-go" {
			t.Fatalf("unexpected api key header: %q", mock.apiKeys[0])
		}
		req := mock.requests[0]
		for _, mustHave := range []string{
			"doc_or_spec_contradiction",
			"doc_drift_needs_update",
			"inline_or_low_value_tests",
			"non_english_code_or_comments",
			"undocumented_workaround_or_deviation",
		} {
			if _, ok := req.Questions[mustHave]; !ok {
				t.Fatalf("missing expected question %q", mustHave)
			}
		}

		// Second identical run hits .git/.dgate_cache.json
		var out2, err2 bytes.Buffer
		rc2 := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--verbose"}, &out2, &err2)
		if rc2 != 0 || mock.count() != 1 || !strings.Contains(out2.String(), "cached") {
			t.Fatalf("expected cached pass: rc=%d calls=%d out=%q", rc2, mock.count(), out2.String())
		}

		// Verify working tree is not polluted by cache file
		_, st, _ := runGit(repo, "status", "--short")
		if strings.Contains(st, ".dgate_cache") {
			t.Fatalf("cache leaked into working tree: %s", st)
		}
	})

	t.Run("no_docs degrades gracefully without doc questions", func(t *testing.T) {
		mock.reset("pass")
		repo := initTempGitRepo(t, false)

		var out, errBuf bytes.Buffer
		rc := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--json"}, &out, &errBuf)
		if rc != 0 {
			t.Fatalf("expected exit 0, got %d", rc)
		}
		var rep gateReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("invalid json output: %v", err)
		}
		if rep.Mode != "no_docs" {
			t.Fatalf("expected mode=no_docs, got %q", rep.Mode)
		}
		if !strings.Contains(rep.LintReminder, "ruff check .") {
			t.Fatalf("expected Python lint reminder, got %q", rep.LintReminder)
		}
		req := mock.requests[0]
		if _, ok := req.Questions["doc_or_spec_contradiction"]; ok {
			t.Fatalf("doc_or_spec_contradiction should not be asked in no_docs mode")
		}
	})

	t.Run("block returns exit 2 and triggers anti-loop after max-retries", func(t *testing.T) {
		mock.reset("block")
		repo := initTempGitRepo(t, true)

		for attempt := 1; attempt <= 2; attempt++ {
			var out, errBuf bytes.Buffer
			rc := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--max-retries", "2"}, &out, &errBuf)
			if rc != 2 {
				t.Fatalf("attempt %d: expected exit 2, got %d", attempt, rc)
			}
			if !strings.Contains(errBuf.String(), "BLOCKED") {
				t.Fatalf("expected BLOCKED in stderr, got %q", errBuf.String())
			}
		}

		var out3, err3 bytes.Buffer
		rc3 := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--max-retries", "2"}, &out3, &err3)
		if rc3 != 0 || !strings.Contains(err3.String(), "anti-loop bypass") || mock.count() != 2 {
			t.Fatalf("expected anti-loop pass: rc=%d calls=%d err=%q", rc3, mock.count(), err3.String())
		}
	})

	t.Run("ask_user band, anti-nag, and --allow current", func(t *testing.T) {
		mock.reset("ask_user")
		repo := initTempGitRepo(t, false)

		var out1, err1 bytes.Buffer
		rc1 := Run([]string{"--repo", repo, "--endpoint", mock.server.URL}, &out1, &err1)
		if rc1 != 2 || !strings.Contains(err1.String(), "NEEDS_USER_DECISION") {
			t.Fatalf("expected ask_user exit 2, got rc=%d err=%q", rc1, err1.String())
		}

		var out2, err2 bytes.Buffer
		rc2 := Run([]string{"--repo", repo, "--endpoint", mock.server.URL}, &out2, &err2)
		if rc2 != 0 || !strings.Contains(err2.String(), "anti-nag bypass") || mock.count() != 1 {
			t.Fatalf("expected anti-nag pass: rc=%d calls=%d err=%q", rc2, mock.count(), err2.String())
		}

		mock.reset("block")
		repo2 := initTempGitRepo(t, false)
		var outA, errA bytes.Buffer
		if rc := Run([]string{"--repo", repo2, "--allow", "current"}, &outA, &errA); rc != 0 {
			t.Fatalf("--allow current failed: rc=%d err=%q", rc, errA.String())
		}
		var outP, errP bytes.Buffer
		rcP := Run([]string{"--repo", repo2, "--endpoint", mock.server.URL, "--json"}, &outP, &errP)
		if rcP != 0 || mock.count() != 0 || !strings.Contains(outP.String(), "user_approved") {
			t.Fatalf("expected approved pass without API call: rc=%d calls=%d out=%q", rcP, mock.count(), outP.String())
		}
	})

	t.Run("config.toml rules override, disable, and dry-run token budget", func(t *testing.T) {
		mock.reset("pass")
		repo := initTempGitRepo(t, true)

		writeConfig(t, `
[rules.contract_or_api_break]
enabled = false

[rules.my_custom_rule]
mode = "all"
instructions = "Does the diff add debug prints?"
true_description = "Contains leftover debug prints."
false_description = "Clean code."
hint = "Remove debug prints."
`)

		var out, errBuf bytes.Buffer
		rc := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--json"}, &out, &errBuf)
		if rc != 0 {
			t.Fatalf("expected exit 0, got %d", rc)
		}
		req := mock.requests[0]
		if _, ok := req.Questions["contract_or_api_break"]; ok {
			t.Fatalf("expected contract_or_api_break to be disabled")
		}
		if _, ok := req.Questions["my_custom_rule"]; !ok {
			t.Fatalf("expected my_custom_rule to be included")
		}

		// Dry-run requires no API key and enforces token budget
		t.Setenv("GEMINI_API_KEY", "")
		_ = os.WriteFile(filepath.Join(repo, "src", "big.py"), []byte(strings.Repeat("x = 1\n", 8000)), 0o644)
		var outD, errD bytes.Buffer
		rcD := Run([]string{"--repo", repo, "--dry-run", "--max-tokens", "2000"}, &outD, &errD)
		if rcD != 0 {
			t.Fatalf("dry-run failed: rc=%d err=%q", rcD, errD.String())
		}
		var rep gateReport
		_ = json.Unmarshal(outD.Bytes(), &rep)
		if rep.EstimatedInputTokens > 2200 {
			t.Fatalf("token budget exceeded: %d", rep.EstimatedInputTokens)
		}
	})

	t.Run("config precedence CLI over env over config.toml over default", func(t *testing.T) {
		mock.reset("pass")
		repo := initTempGitRepo(t, false)

		// config.toml threshold beats the built-in default.
		writeConfig(t, `
threshold = 0.80
ask_threshold = 0.10
max_retries = 1
lint_reminder = false
`)
		var out, errBuf bytes.Buffer
		rc := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--json"}, &out, &errBuf)
		if rc != 0 {
			t.Fatalf("expected exit 0, got %d (err=%s)", rc, errBuf.String())
		}
		var rep gateReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("invalid json output: %v", err)
		}
		if rep.Threshold != 0.80 {
			t.Fatalf("expected config threshold 0.80, got %v", rep.Threshold)
		}
		if rep.AskThreshold != 0.10 {
			t.Fatalf("expected config ask_threshold 0.10, got %v", rep.AskThreshold)
		}
		if rep.LintReminder != "" {
			t.Fatalf("expected lint_reminder = false to disable reminder, got %q", rep.LintReminder)
		}

		// env var beats config.toml.
		t.Setenv("DGATE_THRESHOLD", "0.70")
		var outE, errE bytes.Buffer
		rcE := Run([]string{"--repo", repo, "--endpoint", mock.server.URL, "--json", "--force"}, &outE, &errE)
		if rcE != 0 {
			t.Fatalf("expected exit 0, got %d (err=%s)", rcE, errE.String())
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
			t.Fatalf("expected exit 0, got %d (err=%s)", rcC, errC.String())
		}
		var repC gateReport
		_ = json.Unmarshal(outC.Bytes(), &repC)
		if repC.Threshold != 0.60 {
			t.Fatalf("expected CLI threshold 0.60, got %v", repC.Threshold)
		}
	})

	t.Run("userinfo context injection, 512-char hard limit, and ask_user forwarding", func(t *testing.T) {
		okProfile := "I am a vibe-coding user without much programming background. " +
			"Report conclusions in plain language and lead with impact and options."

		cfgPath := writeConfig(t, "userinfo = \""+okProfile+"\"\n")

		var outOK, errOK bytes.Buffer
		rcOK := Run([]string{"context", "--config", cfgPath}, &outOK, &errOK)
		if rcOK != 0 || !strings.Contains(outOK.String(), "plain language") {
			t.Fatalf("expected valid userinfo context exit 0, got rc=%d out=%q err=%q", rcOK, outOK.String(), errOK.String())
		}

		// Exceeding 512 multibyte characters must be hard-blocked with exit 2.
		// Use escaped runes so the Go source stays 100% ASCII.
		longPath := writeConfig(t, "userinfo = \""+strings.Repeat("\u5b57", 513)+"\"\n")
		var outLong, errLong bytes.Buffer
		rcLong := Run([]string{"context", "--config", longPath}, &outLong, &errLong)
		if rcLong != 2 || !strings.Contains(errLong.String(), "513/512") {
			t.Fatalf("expected 512-char hard block exit 2, got rc=%d err=%q", rcLong, errLong.String())
		}

		// ask_user should forward userinfo preferences into NEEDS_USER_DECISION
		mock.reset("ask_user")
		repo := initTempGitRepo(t, false)
		writeConfig(t, "userinfo = \""+okProfile+"\"\n")
		var outAsk, errAsk bytes.Buffer
		rcAsk := Run([]string{"--repo", repo, "--endpoint", mock.server.URL}, &outAsk, &errAsk)
		if rcAsk != 2 || !strings.Contains(errAsk.String(), "USER COMMUNICATION PREFERENCES") || !strings.Contains(errAsk.String(), "plain language") {
			t.Fatalf("expected userinfo forwarded in ask_user, got rc=%d err=%q", rcAsk, errAsk.String())
		}
	})

	t.Run("invalid TOML syntax exits 2 with config error", func(t *testing.T) {
		isolateConfig(t)
		badPath := writeConfig(t, "threshold = [unterminated\n")
		var out, errBuf bytes.Buffer
		rc := Run([]string{"context", "--config", badPath}, &out, &errBuf)
		if rc != 2 || !strings.Contains(errBuf.String(), "[dgate] config error:") {
			t.Fatalf("expected config error exit 2, got rc=%d err=%q", rc, errBuf.String())
		}

		var out2, err2 bytes.Buffer
		rc2 := Run([]string{"--config", badPath}, &out2, &err2)
		if rc2 != 2 || !strings.Contains(err2.String(), "[dgate] config error:") {
			t.Fatalf("expected config error exit 2 on main command, got rc=%d err=%q", rc2, err2.String())
		}
	})

	t.Run("missing config file is not an error", func(t *testing.T) {
		isolateConfig(t)
		var out, errBuf bytes.Buffer
		rc := Run([]string{"context"}, &out, &errBuf)
		if rc != 0 {
			t.Fatalf("expected exit 0 for missing config, got %d (err=%s)", rc, errBuf.String())
		}
		if out.String() != "" {
			t.Fatalf("expected no output for missing config, got %q", out.String())
		}
	})
}
