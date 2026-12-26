package dgate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/BurntSushi/toml"
)

const maxBootstrapPromptChars = 1024

// envFileName is the secret file that holds the Layer 2 API key. It is
// resolved next to the global config.toml (default ~/.config/dgate/.env) so
// the key never lives in the config file and never inside a repository.
const envFileName = ".env"

// apiKeyEnvVar is the single supported .env key name.
const apiKeyEnvVar = "DGATE_GEMINI_API_KEY"

// defaultConfigPath returns ~/.config/dgate/config.toml (empty when no home
// directory can be determined, in which case config loading is skipped).
func defaultConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "dgate", "config.toml")
}

// defaultEnvFilePath returns ~/.config/dgate/.env, or empty without a home dir.
func defaultEnvFilePath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "dgate", envFileName)
}

// resolveEnvFilePath returns the secret file location. It follows the
// resolved config file so `--config /some/dir/config.toml` looks for
// `/some/dir/.env`, keeping both files together. An empty config path
// (no home directory) yields an empty result and env loading is skipped.
func resolveEnvFilePath(configPath string) string {
	if strings.TrimSpace(configPath) == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(configPath), envFileName)
}

// parseEnvFile parses a minimal KEY=VALUE secret file. It is deliberately
// not a shell: nothing is expanded, no command substitution runs, and values
// may be single- or double-quoted. Comments (#) and blank lines are skipped;
// a leading `export ` is tolerated so an existing shell snippet still works.
// Later duplicate keys override earlier ones.
func parseEnvFile(data string) map[string]string {
	out := map[string]string{}
	for _, rawLine := range strings.Split(data, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		eq := strings.Index(line, "=")
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		if key == "" || strings.ContainsAny(key, " \t") {
			continue
		}
		val := strings.TrimSpace(line[eq+1:])
		if len(val) >= 2 {
			if (val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'') {
				val = val[1 : len(val)-1]
			}
		}
		out[key] = strings.TrimSpace(val)
	}
	return out
}

// loadEnvFile reads the secret file at path. A missing or unreadable file is
// not an error: it returns an empty map with exists=false so callers can tell
// "no file" apart from "file with no key".
func loadEnvFile(path string) (map[string]string, bool, error) {
	if strings.TrimSpace(path) == "" {
		return map[string]string{}, false, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if isNotExist(err) {
			return map[string]string{}, false, nil
		}
		return map[string]string{}, false, fmt.Errorf("read %s: %w", envFileName, err)
	}
	return parseEnvFile(string(data)), true, nil
}

// resolveAPIKey picks the Layer 2 API key. The .env file is the only
// supported file source; the process environment is consulted first so CI can
// inject the secret without writing a file. config.toml's api_key is no
// longer read.
func resolveAPIKey(envPath string) string {
	fileVars, _, _ := loadEnvFile(envPath)
	if v := strings.TrimSpace(os.Getenv(apiKeyEnvVar)); v != "" {
		return v
	}
	return strings.TrimSpace(fileVars[apiKeyEnvVar])
}

// deprecatedConfigAPIKeyWarning reports the stderr hint when a config.toml
// still carries api_key. The key is ignored so the file never holds a secret.
func deprecatedConfigAPIKeyWarning(configPath string) string {
	return fmt.Sprintf(
		"%s: `api_key` in this file is IGNORED. Put the key in %s instead:\n  %s=<your-google-ai-studio-key>\n  chmod 600 %s",
		configPath, resolveEnvFilePath(configPath), apiKeyEnvVar, resolveEnvFilePath(configPath),
	)
}

// countNonWhitespaceChars counts Unicode characters excluding whitespace so
// multibyte scripts and concise English lines are measured fairly against
// the 1024-char cap.
func countNonWhitespaceChars(text string) int {
	count := 0
	for _, r := range text {
		if !unicode.IsSpace(r) {
			count++
		}
	}
	return count
}

func expandHomePath(p string) string {
	if p == "" {
		return ""
	}
	if p == "~" || (len(p) >= 2 && p[0] == '~' && (p[1] == '/' || p[1] == filepath.Separator)) {
		home, err := os.UserHomeDir()
		if err == nil && home != "" {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func isNotExist(err error) bool {
	return errors.Is(err, os.ErrNotExist)
}

// scopeConfig defines path-scoped global overrides in ~/.config/dgate/config.toml
// without placing any files inside target repositories.
type scopeConfig struct {
	Path         string                  `toml:"path"`
	LocalOnly    *bool                   `toml:"local_only"`
	LintReminder *bool                   `toml:"lint_reminder"`
	Threshold    *float64                `toml:"threshold"`
	Rules        map[string]userRuleSpec `toml:"rules"`
}

// fileConfig mirrors the optional top-level settings of config.toml.
// Pointer fields stay nil when the corresponding key is absent so the
// precedence chain (CLI flag > env var > config.toml > built-in default)
// can distinguish "unset" from an explicitly written zero value such as
// lint_reminder = false or max_retries = 0.
type fileConfig struct {
	Model              *string                 `toml:"model"`
	Endpoint           *string                 `toml:"endpoint"`
	Threshold          *float64                `toml:"threshold"`
	MaxTokens          *int                    `toml:"max_tokens"`
	MaxRetries         *int                    `toml:"max_retries"`
	RetryBackoffBase   *float64                `toml:"retry_backoff_base"`
	RetryBackoffMax    *float64                `toml:"retry_backoff_max"`
	Timeout            *float64                `toml:"timeout"`
	LintReminder       *bool                   `toml:"lint_reminder"`
	LocalOnlyPaths     []string                `toml:"local_only_paths"`
	LogFile            *string                 `toml:"log_file"`
	LogEnabled         *bool                   `toml:"log_enabled"`
	LogMaxBytes        *int64                  `toml:"log_max_bytes"`
	AllowProjectConfig *bool                   `toml:"allow_project_config"`
	BootstrapPrompt    string                  `toml:"bootstrap_prompt"`
	Rules              map[string]userRuleSpec `toml:"rules"`
	Scopes             []scopeConfig           `toml:"scopes"`
}

// resolveMatchingScopes merges all [[scopes]] entries matching repoRoot in
// order of appearance (later entries override earlier ones). It reuses
// matchesLocalOnlyPaths so ~, directory prefixes, /**, globs, and symlinked
// directories behave identically.
func resolveMatchingScopes(repoRoot string, scopes []scopeConfig) (*bool, *bool, *float64, map[string]userRuleSpec) {
	var localOnly *bool
	var lintReminder *bool
	var threshold *float64
	var rules map[string]userRuleSpec

	for _, sc := range scopes {
		if strings.TrimSpace(sc.Path) == "" {
			continue
		}
		if !matchesLocalOnlyPaths(repoRoot, []string{sc.Path}) {
			continue
		}
		if sc.LocalOnly != nil {
			v := *sc.LocalOnly
			localOnly = &v
		}
		if sc.LintReminder != nil {
			v := *sc.LintReminder
			lintReminder = &v
		}
		if sc.Threshold != nil {
			v := *sc.Threshold
			threshold = &v
		}
		if len(sc.Rules) > 0 {
			rules = mergeRuleMaps(rules, sc.Rules)
		}
	}
	return localOnly, lintReminder, threshold, rules
}

// bootstrapPromptLimitError marks a bootstrap_prompt value that exceeds the hard cap so the
// caller can report it as a BLOCKED gate result instead of a config error.
type bootstrapPromptLimitError struct {
	count int
}

func (e *bootstrapPromptLimitError) Error() string {
	return fmt.Sprintf(
		"config.toml bootstrap_prompt exceeds the hard %d-character limit (%d/%d non-whitespace chars); trim it to stay concise",
		maxBootstrapPromptChars, e.count, maxBootstrapPromptChars,
	)
}

func isBootstrapPromptLimitError(err error) bool {
	var bl *bootstrapPromptLimitError
	return errors.As(err, &bl)
}

// loadConfig reads and validates the TOML config file at path.
// A missing file is not an error: it returns a zero config with exists=false.
// Undecoded (forward-compatible) keys are intentionally ignored so newer
// config files keep working with older binaries. The returned legacyAPIKey
// flag is true when the file still contains a top-level `api_key`, which is
// ignored (secrets belong in the .env file) but worth a stderr hint.
func loadConfig(path string) (cfg fileConfig, exists bool, legacyAPIKey bool, err error) {
	if strings.TrimSpace(path) == "" {
		return fileConfig{}, false, false, nil
	}
	var meta toml.MetaData
	meta, err = toml.DecodeFile(path, &cfg)
	if err != nil {
		if isNotExist(err) {
			return fileConfig{}, false, false, nil
		}
		return fileConfig{}, false, false, fmt.Errorf("read config.toml: %w", err)
	}
	for _, k := range meta.Undecoded() {
		if len(k) == 1 && strings.EqualFold(k[0], "api_key") {
			legacyAPIKey = true
		}
	}
	cfg.BootstrapPrompt = strings.TrimSpace(cfg.BootstrapPrompt)
	if cfg.BootstrapPrompt != "" {
		n := countNonWhitespaceChars(cfg.BootstrapPrompt)
		if n > maxBootstrapPromptChars {
			return fileConfig{}, true, legacyAPIKey, &bootstrapPromptLimitError{count: n}
		}
	}
	return cfg, true, legacyAPIKey, nil
}
