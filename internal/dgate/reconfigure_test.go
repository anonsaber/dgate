package dgate

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReconfigureCreatesAndForceTwiceRewrites(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("DGATE_GEMINI_API_KEY=test\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	var out, errOut bytes.Buffer
	if rc := Run([]string{"reconfigure", "--config", configPath}, &out, &errOut); rc != 0 {
		t.Fatalf("first reconfigure rc=%d stderr=%q", rc, errOut.String())
	}
	seeded, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read seeded config: %v", err)
	}
	if !strings.Contains(string(seeded), "[rules.unnecessary_over_engineering]") {
		t.Fatalf("seeded config missing default rule:\n%s", seeded)
	}
	if info, err := os.Stat(configPath); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("seeded config mode = %v, err = %v; want 0600", info.Mode().Perm(), err)
	}

	// Hand-edit, then verify zero and one --force both refuse.
	if err := os.WriteFile(configPath, []byte("# hand tuned\n"), 0o600); err != nil {
		t.Fatalf("hand-edit config: %v", err)
	}
	for _, args := range [][]string{
		{"reconfigure", "--config", configPath},
		{"reconfigure", "--config", configPath, "--force"},
	} {
		out.Reset()
		errOut.Reset()
		if rc := Run(args, &out, &errOut); rc == 0 {
			t.Fatalf("Run(%v) rc=0, want refusal; stdout=%q", args, out.String())
		}
		if !strings.Contains(errOut.String(), "--force --force") {
			t.Fatalf("Run(%v) stderr=%q, want --force --force hint", args, errOut.String())
		}
		raw, _ := os.ReadFile(configPath)
		if string(raw) != "# hand tuned\n" {
			t.Fatalf("Run(%v) modified existing config: %q", args, raw)
		}
	}

	out.Reset()
	errOut.Reset()
	if rc := Run([]string{"reconfigure", "--config", configPath, "--force", "--force"}, &out, &errOut); rc != 0 {
		t.Fatalf("double-force reconfigure rc=%d stderr=%q", rc, errOut.String())
	}
	raw, _ := os.ReadFile(configPath)
	if !strings.Contains(string(raw), "bootstrap_prompt") || strings.Contains(string(raw), "hand tuned") {
		t.Fatalf("double-force did not rewrite defaults:\n%s", raw)
	}
	envRaw, _ := os.ReadFile(envPath)
	if string(envRaw) != "DGATE_GEMINI_API_KEY=test\n" {
		t.Fatalf(".env was touched: %q", envRaw)
	}
}
