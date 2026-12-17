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

const maxUserInfoChars = 512

// defaultConfigPath returns ~/.config/dgate/config.toml (empty when no home
// directory can be determined, in which case config loading is skipped).
func defaultConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "dgate", "config.toml")
}

// countNonWhitespaceChars counts Unicode characters excluding whitespace so
// multibyte scripts and concise English lines are measured fairly against
// the 512-char cap.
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
	APIKey             *string                 `toml:"api_key"`
	Threshold          *float64                `toml:"threshold"`
	MaxTokens          *int                    `toml:"max_tokens"`
	MaxRetries         *int                    `toml:"max_retries"`
	Timeout            *float64                `toml:"timeout"`
	LintReminder       *bool                   `toml:"lint_reminder"`
	LocalOnlyPaths     []string                `toml:"local_only_paths"`
	LogFile            *string                 `toml:"log_file"`
	LogEnabled         *bool                   `toml:"log_enabled"`
	LogMaxBytes        *int64                  `toml:"log_max_bytes"`
	AllowProjectConfig *bool                   `toml:"allow_project_config"`
	UserInfo           string                  `toml:"userinfo"`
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

// userInfoLimitError marks a userinfo value that exceeds the hard cap so the
// caller can report it as a BLOCKED gate result instead of a config error.
type userInfoLimitError struct {
	count int
}

func (e *userInfoLimitError) Error() string {
	return fmt.Sprintf(
		"config.toml userinfo exceeds the hard %d-character limit (%d/%d non-whitespace chars); trim it to stay concise",
		maxUserInfoChars, e.count, maxUserInfoChars,
	)
}

func isUserInfoLimitError(err error) bool {
	var ul *userInfoLimitError
	return errors.As(err, &ul)
}

// loadConfig reads and validates the TOML config file at path.
// A missing file is not an error: it returns a zero config with exists=false.
// Undecoded (forward-compatible) keys are intentionally ignored so newer
// config files keep working with older binaries.
func loadConfig(path string) (fileConfig, bool, error) {
	if strings.TrimSpace(path) == "" {
		return fileConfig{}, false, nil
	}
	var cfg fileConfig
	_, err := toml.DecodeFile(path, &cfg)
	if err != nil {
		if isNotExist(err) {
			return fileConfig{}, false, nil
		}
		return fileConfig{}, false, fmt.Errorf("read config.toml: %w", err)
	}
	cfg.UserInfo = strings.TrimSpace(cfg.UserInfo)
	if cfg.UserInfo != "" {
		n := countNonWhitespaceChars(cfg.UserInfo)
		if n > maxUserInfoChars {
			return fileConfig{}, true, &userInfoLimitError{count: n}
		}
	}
	return cfg, true, nil
}
