package dgate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseEnvFile(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want map[string]string
	}{
		{
			name: "plain, quoted, comments, blank lines, export prefix",
			in: "# comment\n\nDGATE_GEMINI_API_KEY=abc\n" +
				"QUOTED=\"has spaces\"\n" +
				"SINGLE='single'\n" +
				"export EXPORTED=yes\n" +
				"  SPACED  =  trimmed  \n" +
				"NO_EQUALS_LINE\n",
			want: map[string]string{
				"DGATE_GEMINI_API_KEY": "abc",
				"QUOTED":               "has spaces",
				"SINGLE":               "single",
				"EXPORTED":             "yes",
				"SPACED":               "trimmed",
			},
		},
		{
			name: "later duplicate wins",
			in:   "K=first\nK=second\n",
			want: map[string]string{"K": "second"},
		},
		{
			name: "crlf line endings",
			in:   "K=value\r\n",
			want: map[string]string{"K": "value"},
		},
		{
			name: "no shell expansion or command substitution",
			in:   "A=$HOME\nB=`whoami`\nC=$(id)\n",
			want: map[string]string{"A": "$HOME", "B": "`whoami`", "C": "$(id)"},
		},
		{
			name: "key with spaces is rejected",
			in:   "BAD KEY=v\n",
			want: map[string]string{},
		},
		{
			name: "value containing equals sign is preserved",
			in:   "URL=https://x/?a=1&b=2\n",
			want: map[string]string{"URL": "https://x/?a=1&b=2"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseEnvFile(tc.in)
			if len(got) != len(tc.want) {
				t.Fatalf("got %d keys %v, want %d keys %v", len(got), got, len(tc.want), tc.want)
			}
			for k, want := range tc.want {
				if got[k] != want {
					t.Errorf("key %q: got %q, want %q", k, got[k], want)
				}
			}
		})
	}
}

func TestResolveEnvFilePath(t *testing.T) {
	if got := resolveEnvFilePath("/etc/dgate/config.toml"); got != "/etc/dgate/.env" {
		t.Fatalf("expected sibling .env, got %q", got)
	}
	if got := resolveEnvFilePath(""); got != "" {
		t.Fatalf("expected empty for empty config path, got %q", got)
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		if got := defaultEnvFilePath(); got != filepath.Join(home, ".config", "dgate", ".env") {
			t.Fatalf("unexpected default .env path %q", got)
		}
	}
}

func TestResolveAPIKeyPrecedence(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("DGATE_GEMINI_API_KEY=file-new\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("new name from .env", func(t *testing.T) {
		t.Setenv("DGATE_GEMINI_API_KEY", "")
		if got := resolveAPIKey(envPath); got != "file-new" {
			t.Fatalf("got %q, want file-new", got)
		}
	})

	t.Run("process env beats .env", func(t *testing.T) {
		t.Setenv("DGATE_GEMINI_API_KEY", "proc-new")
		if got := resolveAPIKey(envPath); got != "proc-new" {
			t.Fatalf("got %q, want proc-new", got)
		}
	})

	t.Run("unknown key names are ignored", func(t *testing.T) {
		other := filepath.Join(dir, "other.env")
		if err := os.WriteFile(other, []byte("GEMINI_API_KEY=old-name\nDGATE_API_KEY=old-name\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DGATE_GEMINI_API_KEY", "")
		if got := resolveAPIKey(other); got != "" {
			t.Fatalf("got %q, want empty (only DGATE_GEMINI_API_KEY is read)", got)
		}
	})

	t.Run("missing file yields empty key, not an error", func(t *testing.T) {
		t.Setenv("DGATE_GEMINI_API_KEY", "")
		if got := resolveAPIKey(filepath.Join(dir, "absent.env")); got != "" {
			t.Fatalf("got %q, want empty", got)
		}
		if got := resolveAPIKey(""); got != "" {
			t.Fatalf("got %q, want empty for empty path", got)
		}
	})
}

func TestLoadConfigFlagsLegacyAPIKey(t *testing.T) {
	dir := t.TempDir()

	withKey := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(withKey, []byte("api_key = \"x\"\nthreshold = 0.5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, exists, legacy, err := loadConfig(withKey)
	if err != nil || !exists {
		t.Fatalf("unexpected load error exists=%v err=%v", exists, err)
	}
	if !legacy {
		t.Fatal("expected legacy api_key to be flagged")
	}
	if cfg.Threshold == nil || *cfg.Threshold != 0.5 {
		t.Fatalf("expected threshold to still load, got %v", cfg.Threshold)
	}

	noKey := filepath.Join(dir, "plain.toml")
	if err := os.WriteFile(noKey, []byte("threshold = 0.5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, legacy, err := loadConfig(noKey); err != nil || legacy {
		t.Fatalf("expected no legacy flag, got legacy=%v err=%v", legacy, err)
	}

	// api_key nested inside a rule table is not the top-level key.
	nested := filepath.Join(dir, "nested.toml")
	if err := os.WriteFile(nested, []byte("[rules.foo]\napi_key = \"x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, legacy, err := loadConfig(nested); err != nil || legacy {
		t.Fatalf("nested api_key must not be flagged, got legacy=%v err=%v", legacy, err)
	}
}

func TestListOverrideWarnings(t *testing.T) {
	global := map[string]userRuleSpec{
		"non_english_code_or_comments": {CommentLanguages: []string{"zh", "ja"}},
	}
	project := map[string]userRuleSpec{
		"non_english_code_or_comments": {CommentLanguages: []string{"ko"}},
	}
	warnings := listOverrideWarnings(global, project)
	if len(warnings) != 1 {
		t.Fatalf("expected 1 warning, got %v", warnings)
	}
	for _, want := range []string{"[zh ja]", "[ko]", "replaced, never merged", "Restate every value"} {
		if !strings.Contains(warnings[0], want) {
			t.Fatalf("warning %q missing %q", warnings[0], want)
		}
	}

	if got := listOverrideWarnings(global, nil); len(got) != 0 {
		t.Fatalf("expected no warnings without project rules, got %v", got)
	}
	// Project sets the list but global does not: nothing was silently dropped.
	if got := listOverrideWarnings(nil, project); len(got) != 0 {
		t.Fatalf("expected no warning when nothing is inherited, got %v", got)
	}
}
