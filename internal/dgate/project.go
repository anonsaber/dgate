package dgate

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// projectPathRule defines folder- or file-scoped rule overrides inside
// <repo>/.dgate/project.toml.
type projectPathRule struct {
	Match  string                  `toml:"match"`
	Ignore *bool                   `toml:"ignore"`
	Rules  map[string]userRuleSpec `toml:"rules"`
}

// projectConfig is the strict security-whitelisted schema for
// <repo>/.dgate/project.toml. Security-sensitive global settings (api_key,
// endpoint, model, local_only*, log_*, bootstrap_prompt, threshold, etc.) are
// deliberately absent from this struct so untrusted repositories cannot alter
// them.
type projectConfig struct {
	LintReminder *bool                   `toml:"lint_reminder"`
	Rules        map[string]userRuleSpec `toml:"rules"`
	Paths        []projectPathRule       `toml:"paths"`
}

var forbiddenProjectKeys = map[string]bool{
	"api_key":              true,
	"endpoint":             true,
	"model":                true,
	"local_only_paths":     true,
	"local_only":           true,
	"log_file":             true,
	"log_enabled":          true,
	"log_max_bytes":        true,
	"bootstrap_prompt":     true,
	"max_tokens":           true,
	"timeout":              true,
	"threshold":            true,
	"max_retries":          true,
	"retry_backoff_base":   true,
	"retry_backoff_max":    true,
	"allow_project_config": true,
	"scopes":               true,
}

// loadProjectConfig loads <repoRoot>/.dgate/project.toml if present.
// Any forbidden global security/transport keys present in the file are
// ignored and returned in ignoredForbidden so the caller can warn on stderr.
func loadProjectConfig(repoRoot string) (projectConfig, []string, bool, error) {
	if strings.TrimSpace(repoRoot) == "" {
		return projectConfig{}, nil, false, nil
	}
	path := filepath.Join(repoRoot, ".dgate", "project.toml")
	var proj projectConfig
	md, err := toml.DecodeFile(path, &proj)
	if err != nil {
		if isNotExist(err) {
			return projectConfig{}, nil, false, nil
		}
		return projectConfig{}, nil, true, fmt.Errorf("read .dgate/project.toml: %w", err)
	}

	seen := map[string]bool{}
	var ignoredForbidden []string
	for _, key := range md.Undecoded() {
		if len(key) == 0 {
			continue
		}
		top := strings.ToLower(key[0])
		if forbiddenProjectKeys[top] && !seen[top] {
			seen[top] = true
			ignoredForbidden = append(ignoredForbidden, key[0])
		}
	}
	sort.Strings(ignoredForbidden)
	return proj, ignoredForbidden, true, nil
}

// mergeRuleSpec merges override fields on top of base without clobbering
// unspecified fields (for example, overriding only `hint` keeps `mode` empty
// so built-in cloud rules retain their default with_docs mode).
func mergeRuleSpec(base, override userRuleSpec) userRuleSpec {
	out := base
	if override.Enabled != nil {
		v := *override.Enabled
		out.Enabled = &v
	}
	if override.Mode != "" {
		out.Mode = override.Mode
	}
	if override.Instructions != "" {
		out.Instructions = override.Instructions
	}
	if override.TrueDescription != "" {
		out.TrueDescription = override.TrueDescription
	}
	if override.FalseDescription != "" {
		out.FalseDescription = override.FalseDescription
	}
	if override.Hint != "" {
		out.Hint = override.Hint
	}
	if override.CommentLanguages != nil {
		cp := make([]string, len(override.CommentLanguages))
		copy(cp, override.CommentLanguages)
		out.CommentLanguages = cp
	}
	if override.PunctuationWidths != nil {
		cp := make([]string, len(override.PunctuationWidths))
		copy(cp, override.PunctuationWidths)
		out.PunctuationWidths = cp
	}
	return out
}

// listOverrideWarnings reports rules whose list-valued fields (comment_languages,
// punctuation_widths) are redefined by the project file. Those fields replace
// the inherited list instead of extending it, so a project that writes
// comment_languages = ["ko"] does NOT keep a global ["zh", "ja"]. The note
// names the inherited values so the full replacement is never silent.
func listOverrideWarnings(globalRules, projectRules map[string]userRuleSpec) []string {
	if len(projectRules) == 0 {
		return nil
	}
	names := make([]string, 0, len(projectRules))
	for name := range projectRules {
		names = append(names, name)
	}
	sort.Strings(names)

	var out []string
	for _, name := range names {
		proj := projectRules[name]
		base := globalRules[name]
		var fields []string
		if len(proj.CommentLanguages) > 0 && len(base.CommentLanguages) > 0 {
			fields = append(fields, fmt.Sprintf(
				"comment_languages %v -> %v", base.CommentLanguages, proj.CommentLanguages))
		}
		if len(proj.PunctuationWidths) > 0 && len(base.PunctuationWidths) > 0 {
			fields = append(fields, fmt.Sprintf(
				"punctuation_widths %v -> %v", base.PunctuationWidths, proj.PunctuationWidths))
		}
		if len(fields) == 0 {
			continue
		}
		out = append(out, fmt.Sprintf(
			".dgate/project.toml replaces the inherited %s list(s) for rule %q; lists are replaced, never merged. Restate every value you still want. (%s)",
			"comment_languages/punctuation_widths", name, strings.Join(fields, "; ")))
	}
	return out
}

// mergeRuleMaps merges two rule maps field by field (see mergeRuleSpec).
func mergeRuleMaps(base, override map[string]userRuleSpec) map[string]userRuleSpec {
	if len(base) == 0 && len(override) == 0 {
		return nil
	}
	out := make(map[string]userRuleSpec, len(base)+len(override))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range override {
		if prev, ok := out[k]; ok {
			out[k] = mergeRuleSpec(prev, v)
		} else {
			out[k] = v
		}
	}
	return out
}

// matchRepoRelPath matches a repo-relative file path against a [[paths]] match
// pattern. Supports directory prefixes (dir, dir/), recursive globs (dir/**,
// **/*.ext, a/**/b/*.go), single-level globs (dir/*), and basename globs (*.ext).
func matchRepoRelPath(relPath, rawPattern string) bool {
	rel := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(relPath)), "./")
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" || rel == "." {
		return false
	}

	pat := strings.TrimSpace(rawPattern)
	if pat == "" {
		return false
	}
	pat = filepath.ToSlash(pat)
	pat = strings.TrimPrefix(pat, "./")
	pat = strings.TrimPrefix(pat, "/")
	if pat == "" {
		return false
	}

	// Trailing slash means recursive directory match. Normalize wildcard dir
	// patterns (e.g. "packages/*/generated/") to "/**" so globs still expand.
	if strings.HasSuffix(pat, "/") {
		prefix := strings.TrimRight(pat, "/")
		if prefix == "" {
			return false
		}
		if !strings.ContainsAny(prefix, "*?[") {
			return rel == prefix || strings.HasPrefix(rel, prefix+"/")
		}
		pat = prefix + "/**"
	}

	// Plain path without glob metacharacters matches exact file or directory prefix.
	if !strings.ContainsAny(pat, "*?[") {
		cleanPat := filepath.ToSlash(filepath.Clean(pat))
		return rel == cleanPat || strings.HasPrefix(rel, cleanPat+"/")
	}

	// Pattern without '/' matches either full path or basename (e.g. "*.gen.go").
	if !strings.Contains(pat, "/") {
		if ok, err := filepath.Match(pat, rel); err == nil && ok {
			return true
		}
		if ok, err := filepath.Match(pat, filepath.Base(rel)); err == nil && ok {
			return true
		}
		return false
	}

	return matchGlobSegments(strings.Split(rel, "/"), strings.Split(pat, "/"))
}

func matchGlobSegments(pathSegs, patSegs []string) bool {
	m := len(pathSegs)
	n := len(patSegs)
	// memo stores 0 = unvisited, 1 = false, 2 = true to guarantee O(m*n) time
	// even on pathological patterns with repeated "**" segments.
	memo := make([]uint8, (m+1)*(n+1))
	var dp func(i, j int) bool
	dp = func(i, j int) bool {
		idx := i*(n+1) + j
		if memo[idx] != 0 {
			return memo[idx] == 2
		}
		var res bool
		switch {
		case j == n:
			res = (i == m)
		case patSegs[j] == "**":
			// "**" matches zero or more path segments.
			res = dp(i, j+1) || (i < m && dp(i+1, j))
		case i == m:
			res = false
		default:
			ok, err := filepath.Match(patSegs[j], pathSegs[i])
			res = (err == nil && ok && dp(i+1, j+1))
		}
		if res {
			memo[idx] = 2
		} else {
			memo[idx] = 1
		}
		return res
	}
	return dp(0, 0)
}

// resolveFileLocalRules computes the effective Layer 1 rules for a single
// changed file by layering matching [[paths]] entries onto repoRules.
//
// `ignore = true` is a "this tree is not application source code" switch. It
// disables the two source-oriented Layer 1 rules for matching files:
//
//   - non_english_code_or_comments — no longer blocks localized comments or
//     string literals (docs, content, copy, fixtures, test data).
//   - inline_unit_tests — no longer looks for test bodies inside production
//     source files (a test/ tree is not "tests hidden in source").
//
// invariant_protection stays ON, because an @invariant lock inside a vendored
// or generated tree is exactly what must not be silently rewritten. Disable it
// explicitly via [paths.rules.invariant_protection] enabled = false only when
// the tree genuinely contains no protected implementations.
//
// Non-source files (Markdown, JSON, data) are never subject to either rule in
// the first place, so `ignore = true` is a no-op for them and is not needed
// merely to document a docs/ tree.
func resolveFileLocalRules(relPath string, repoRules map[string]userRuleSpec, projectPaths []projectPathRule) map[string]userRuleSpec {
	if len(projectPaths) == 0 {
		return repoRules
	}
	var eff map[string]userRuleSpec
	cloned := false
	ensureClone := func() {
		if !cloned {
			eff = mergeRuleMaps(repoRules, nil)
			if eff == nil {
				eff = map[string]userRuleSpec{}
			}
			cloned = true
		}
	}

	for _, pr := range projectPaths {
		if !matchRepoRelPath(relPath, pr.Match) {
			continue
		}
		if pr.Ignore != nil && *pr.Ignore {
			ensureClone()
			f := false
			eff["non_english_code_or_comments"] = mergeRuleSpec(eff["non_english_code_or_comments"], userRuleSpec{Enabled: &f})
			eff["inline_unit_tests"] = mergeRuleSpec(eff["inline_unit_tests"], userRuleSpec{Enabled: &f})
		}
		if len(pr.Rules) > 0 {
			ensureClone()
			eff = mergeRuleMaps(eff, pr.Rules)
		}
	}
	if !cloned {
		return repoRules
	}
	return eff
}

// mergeMatchingPathSemanticRules activates [[paths]] rules for Layer 2 only
// when at least one changed file in the current diff matches the path pattern.
func mergeMatchingPathSemanticRules(repoRules map[string]userRuleSpec, changedFiles []string, projectPaths []projectPathRule) map[string]userRuleSpec {
	if len(projectPaths) == 0 || len(changedFiles) == 0 {
		return repoRules
	}
	eff := repoRules
	for _, pr := range projectPaths {
		if len(pr.Rules) == 0 {
			continue
		}
		matched := false
		for _, f := range changedFiles {
			if matchRepoRelPath(f, pr.Match) {
				matched = true
				break
			}
		}
		if matched {
			eff = mergeRuleMaps(eff, pr.Rules)
		}
	}
	return eff
}
