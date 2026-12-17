package dgate

import (
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// localFinding represents a deterministic Layer 1 violation with an exact
// file:line location and source snippet so the main AI can fix it directly
// without guesswork.
type localFinding struct {
	Rule    string `json:"rule"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	Snippet string `json:"snippet"`
	Hint    string `json:"hint"`
}

var localRuleNames = map[string]bool{
	"non_english_code_or_comments": true,
	"inline_unit_tests":            true,
	"invariant_protection":         true,
}

var localRuleHints = map[string]string{
	"non_english_code_or_comments": "Write source code identifiers and comments in English.",
	"inline_unit_tests":            "Move unit tests out of production source files into dedicated test files.",
	"invariant_protection":         "Protected real-world non-standard implementation marked with @invariant; do not refactor it unless explicitly instructed by the user.",
}

var sourceCodeExtensions = map[string]bool{
	".go": true, ".rs": true, ".py": true,
	".js": true, ".jsx": true, ".ts": true, ".tsx": true, ".mjs": true, ".cjs": true,
	".c": true, ".cc": true, ".cpp": true, ".cxx": true, ".h": true, ".hpp": true,
	".java": true, ".kt": true, ".swift": true, ".rb": true, ".php": true,
	".cs": true, ".sh": true, ".bash": true, ".lua": true, ".zig": true,
	".dart": true, ".sql": true,
}

var braceBlockExtensions = map[string]bool{
	".go": true, ".rs": true,
	".js": true, ".jsx": true, ".ts": true, ".tsx": true, ".mjs": true, ".cjs": true,
	".c": true, ".cc": true, ".cpp": true, ".cxx": true, ".h": true, ".hpp": true,
	".java": true, ".kt": true, ".swift": true, ".cs": true, ".php": true,
	".zig": true, ".dart": true,
}

var indentBlockExtensions = map[string]bool{
	".py": true, ".yaml": true, ".yml": true,
}

var hashCommentExtensions = map[string]bool{
	".py": true, ".sh": true, ".bash": true, ".rb": true, ".yaml": true, ".yml": true, ".toml": true,
}

var dashCommentExtensions = map[string]bool{
	".sql": true, ".lua": true,
}

var i18nPathSegments = map[string]bool{
	"i18n": true, "l10n": true, "locale": true, "locales": true,
	"translations": true, "lang": true, "messages": true,
}

var testDirSegments = map[string]bool{
	"tests": true, "test": true, "__tests__": true, "spec": true, "specs": true,
}

var (
	hunkHeaderRe     = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)
	rustInlineTestRe = regexp.MustCompile(`^\s*(?:#\[\s*cfg\s*\(\s*test\s*\)\s*\]|(?:pub\s+)?mod\s+tests?\b)`)
	goInlineTestRe   = regexp.MustCompile(`^\s*func\s+Test[A-Z0-9_][A-Za-z0-9_]*\s*\([^)]*\*testing\.T\b`)
	pyInlineTestRe   = regexp.MustCompile(`^\s*(?:class\s+Test[A-Za-z0-9_]*\s*\([^)]*unittest\.TestCase|def\s+test_[A-Za-z0-9_]*\s*\(|.*unittest\.main\s*\()`)
	jsInlineTestRe   = regexp.MustCompile(`(?:import\.meta\.vitest|^(?:describe|test|it)\s*\()`)
)

type diffLine struct {
	line int
	text string
}

type diffInsertion struct {
	newLine   int
	beforeOld int
	text      string
}

type diffHunk struct {
	oldStart   int
	oldCount   int
	newStart   int
	newCount   int
	added      []diffLine
	deleted    []diffLine
	insertions []diffInsertion
}

type diffFile struct {
	oldPath   string
	newPath   string
	isNew     bool
	isDeleted bool
	hunks     []diffHunk
}

func (f diffFile) displayPath() string {
	if f.newPath != "" && f.newPath != "/dev/null" {
		return f.newPath
	}
	return f.oldPath
}

func stripDiffPrefix(p string) string {
	p = strings.TrimSpace(p)
	if idx := strings.IndexByte(p, '\t'); idx >= 0 {
		p = p[:idx]
	}
	p = strings.Trim(p, `"`)
	if p == "/dev/null" {
		return "/dev/null"
	}
	if strings.HasPrefix(p, "a/") || strings.HasPrefix(p, "b/") {
		return p[2:]
	}
	return p
}

func parsePositiveInt(s string, fallback int) int {
	if s == "" {
		return fallback
	}
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return fallback
		}
		n = n*10 + int(s[i]-'0')
	}
	return n
}

func parseUnifiedDiff(diffText string) []diffFile {
	lines := strings.Split(diffText, "\n")
	var files []diffFile
	var curFile *diffFile
	var curHunk *diffHunk
	oldLine := 0
	newLine := 0

	flushHunk := func() {
		if curFile != nil && curHunk != nil {
			curFile.hunks = append(curFile.hunks, *curHunk)
			curHunk = nil
		}
	}
	flushFile := func() {
		flushHunk()
		if curFile != nil {
			files = append(files, *curFile)
			curFile = nil
		}
	}

	for _, raw := range lines {
		if strings.HasPrefix(raw, "diff --git ") {
			flushFile()
			curFile = &diffFile{}
			parts := strings.Fields(raw)
			if len(parts) >= 4 {
				curFile.oldPath = stripDiffPrefix(parts[2])
				curFile.newPath = stripDiffPrefix(parts[3])
			}
			continue
		}
		if curFile == nil {
			continue
		}
		if strings.HasPrefix(raw, "--- ") && curHunk == nil {
			p := stripDiffPrefix(strings.TrimPrefix(raw, "--- "))
			curFile.oldPath = p
			if p == "/dev/null" {
				curFile.isNew = true
			}
			continue
		}
		if strings.HasPrefix(raw, "+++ ") && curHunk == nil {
			p := stripDiffPrefix(strings.TrimPrefix(raw, "+++ "))
			curFile.newPath = p
			if p == "/dev/null" {
				curFile.isDeleted = true
			}
			continue
		}
		if strings.HasPrefix(raw, "@@ ") {
			if m := hunkHeaderRe.FindStringSubmatch(raw); m != nil {
				flushHunk()
				oldStart := parsePositiveInt(m[1], 1)
				oldCount := parsePositiveInt(m[2], 1)
				newStart := parsePositiveInt(m[3], 1)
				newCount := parsePositiveInt(m[4], 1)
				curHunk = &diffHunk{
					oldStart: oldStart,
					oldCount: oldCount,
					newStart: newStart,
					newCount: newCount,
				}
				oldLine = oldStart
				newLine = newStart
			}
			continue
		}
		if curHunk == nil {
			continue
		}
		if strings.HasPrefix(raw, `\ No newline at end of file`) {
			continue
		}
		if len(raw) == 0 {
			oldLine++
			newLine++
			continue
		}
		switch raw[0] {
		case '+':
			text := raw[1:]
			curHunk.added = append(curHunk.added, diffLine{line: newLine, text: text})
			curHunk.insertions = append(curHunk.insertions, diffInsertion{
				newLine:   newLine,
				beforeOld: oldLine,
				text:      text,
			})
			newLine++
		case '-':
			text := raw[1:]
			curHunk.deleted = append(curHunk.deleted, diffLine{line: oldLine, text: text})
			oldLine++
		case ' ':
			oldLine++
			newLine++
		}
	}
	flushFile()
	return files
}

func isSourceCodeFile(relPath string) bool {
	ext := strings.ToLower(filepath.Ext(relPath))
	return sourceCodeExtensions[ext]
}

func isI18nPath(relPath string) bool {
	slash := strings.ToLower(filepath.ToSlash(relPath))
	for _, seg := range strings.Split(slash, "/") {
		if i18nPathSegments[seg] {
			return true
		}
	}
	return false
}

func isTestFile(relPath string) bool {
	slash := filepath.ToSlash(relPath)
	parts := strings.Split(slash, "/")
	for _, seg := range parts[:len(parts)-1] {
		if testDirSegments[strings.ToLower(seg)] {
			return true
		}
	}
	base := strings.ToLower(parts[len(parts)-1])
	if strings.HasPrefix(base, "test_") ||
		strings.Contains(base, ".test.") ||
		strings.Contains(base, ".spec.") ||
		strings.HasSuffix(base, "_test.go") ||
		strings.HasSuffix(base, "_test.rs") ||
		strings.HasSuffix(base, "_test.py") ||
		strings.HasSuffix(base, "_tests.py") ||
		strings.HasSuffix(base, "test.java") ||
		strings.HasSuffix(base, "tests.java") ||
		strings.HasSuffix(base, "test.kt") ||
		strings.HasSuffix(base, "test.cs") ||
		strings.HasSuffix(base, "tests.cs") ||
		strings.HasSuffix(base, "test.swift") ||
		strings.HasSuffix(base, "_spec.rb") ||
		strings.HasSuffix(base, "_test.rb") ||
		strings.HasSuffix(base, "test.php") {
		return true
	}
	return false
}

func trimSnippet(s string) string {
	t := strings.TrimSpace(s)
	if len(t) > 120 {
		return t[:117] + "..."
	}
	return t
}

func hasNonASCIILetter(s string) bool {
	for _, r := range s {
		if r > 0x7F && unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

// splitCodeAndComment separates a single source line into code (with quoted
// string literals stripped so localized UI copy does not false-positive) and
// comment text. It maintains simple block-comment state across adjacent lines.
func splitCodeAndComment(line, ext string, inBlockComment *bool) (string, string) {
	useHash := hashCommentExtensions[ext]
	useDash := dashCommentExtensions[ext]
	useSlash := !useHash && ext != ".lua"
	isRust := ext == ".rs"

	var codeBuf strings.Builder
	var commentBuf strings.Builder

	if *inBlockComment {
		if end := strings.Index(line, "*/"); end >= 0 {
			commentBuf.WriteString(line[:end])
			*inBlockComment = false
			line = line[end+2:]
		} else {
			commentBuf.WriteString(line)
			return "", commentBuf.String()
		}
	}

	// Lines that begin with `*` inside a multi-line C-style docblock whose
	// opening `/*` sits outside the diff hunk are treated as comments.
	trimmed := strings.TrimSpace(line)
	if useSlash && (strings.HasPrefix(trimmed, "* ") || trimmed == "*" || strings.HasPrefix(trimmed, "*/")) {
		return "", line
	}

	inQuote := byte(0)
	escaped := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if inQuote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' && inQuote != '`' {
				escaped = true
				continue
			}
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}

		// Start of comment outside quotes.
		if useSlash && ch == '/' && i+1 < len(line) && line[i+1] == '/' {
			commentBuf.WriteString(line[i+2:])
			break
		}
		if useSlash && ch == '/' && i+1 < len(line) && line[i+1] == '*' {
			rest := line[i+2:]
			if end := strings.Index(rest, "*/"); end >= 0 {
				commentBuf.WriteString(rest[:end])
				commentBuf.WriteByte(' ')
				i = i + 2 + end + 1
				continue
			}
			commentBuf.WriteString(rest)
			*inBlockComment = true
			break
		}
		if useHash && ch == '#' {
			commentBuf.WriteString(line[i+1:])
			break
		}
		if useDash && ch == '-' && i+1 < len(line) && line[i+1] == '-' {
			commentBuf.WriteString(line[i+2:])
			break
		}

		// Start of string or char literal.
		if ch == '"' || ch == '`' {
			inQuote = ch
			codeBuf.WriteByte(' ')
			continue
		}
		if ch == '\'' {
			// In Rust, lifetimes like `'a` or `'static` are not string literals.
			if isRust {
				// Only treat `'x'` or `'\n'` as a char literal.
				if i+2 < len(line) && line[i+2] == '\'' && line[i+1] != '\\' {
					i += 2
					codeBuf.WriteByte(' ')
					continue
				}
				if i+3 < len(line) && line[i+1] == '\\' && line[i+3] == '\'' {
					i += 3
					codeBuf.WriteByte(' ')
					continue
				}
				codeBuf.WriteByte(ch)
				continue
			}
			inQuote = ch
			codeBuf.WriteByte(' ')
			continue
		}

		codeBuf.WriteByte(ch)
	}

	return codeBuf.String(), commentBuf.String()
}

func isCommentLine(line, ext string) bool {
	t := strings.TrimSpace(line)
	if t == "" {
		return false
	}
	if hashCommentExtensions[ext] {
		return strings.HasPrefix(t, "#")
	}
	if dashCommentExtensions[ext] {
		return strings.HasPrefix(t, "--") || strings.HasPrefix(t, "/*") || strings.HasPrefix(t, "*")
	}
	return strings.HasPrefix(t, "//") || strings.HasPrefix(t, "/*") || strings.HasPrefix(t, "*") || strings.HasPrefix(t, "#")
}

func lineHasInvariantComment(line, ext string) bool {
	if !strings.Contains(strings.ToLower(line), "@invariant") {
		return false
	}
	inBlock := false
	_, comment := splitCodeAndComment(line, ext, &inBlock)
	if strings.Contains(strings.ToLower(comment), "@invariant") {
		return true
	}
	return isCommentLine(line, ext)
}

type invariantSpan struct {
	commentLine int
	commentText string
	startLine   int
	endLine     int
}

func leadingIndent(line string) int {
	w := 0
	for _, r := range line {
		if r == ' ' {
			w++
		} else if r == '\t' {
			w += 4
		} else {
			break
		}
	}
	return w
}

func countBracesOutsideStrings(line, ext string, inBlockComment *bool) (int, int) {
	code, _ := splitCodeAndComment(line, ext, inBlockComment)
	opens := strings.Count(code, "{")
	closes := strings.Count(code, "}")
	return opens, closes
}

// findInvariantSpans scans a base-revision file for @invariant comments and
// computes the 1-based inclusive line span [startLine, endLine] covering the
// comment block and its immediately protected code block.
func findInvariantSpans(baseText, ext string) []invariantSpan {
	lines := strings.Split(baseText, "\n")
	n := len(lines)
	var spans []invariantSpan

	for i := 0; i < n; i++ {
		if !lineHasInvariantComment(lines[i], ext) {
			continue
		}
		commentLine := i + 1
		commentText := trimSnippet(lines[i])

		// Walk past contiguous comment lines and at most one blank line.
		j := i + 1
		for j < n && isCommentLine(lines[j], ext) {
			j++
		}
		lastCommentIdx := j - 1
		if j < n && strings.TrimSpace(lines[j]) == "" {
			j++
		}
		if j >= n || strings.TrimSpace(lines[j]) == "" {
			spans = append(spans, invariantSpan{
				commentLine: commentLine,
				commentText: commentText,
				startLine:   commentLine,
				endLine:     lastCommentIdx + 1,
			})
			continue
		}

		codeStartIdx := j
		endIdx := computeProtectedEndIdx(lines, codeStartIdx, ext)
		spans = append(spans, invariantSpan{
			commentLine: commentLine,
			commentText: commentText,
			startLine:   commentLine,
			endLine:     endIdx + 1,
		})
	}
	return spans
}

func computeProtectedEndIdx(lines []string, codeStartIdx int, ext string) int {
	n := len(lines)

	if braceBlockExtensions[ext] {
		// Look ahead briefly for an opening brace belonging to the declaration
		// or statement starting at codeStartIdx.
		maxHeader := codeStartIdx + 4
		if maxHeader >= n {
			maxHeader = n - 1
		}
		inBlock := false
		depth := 0
		opened := false
		maxEnd := codeStartIdx + 80
		if maxEnd >= n {
			maxEnd = n - 1
		}
		for k := codeStartIdx; k <= maxHeader; k++ {
			if k > codeStartIdx && strings.TrimSpace(lines[k]) == "" {
				break
			}
			o, c := countBracesOutsideStrings(lines[k], ext, &inBlock)
			if o > 0 {
				opened = true
			}
			depth += o - c
			if opened && depth <= 0 {
				return k
			}
			if opened {
				for m := k + 1; m <= maxEnd; m++ {
					om, cm := countBracesOutsideStrings(lines[m], ext, &inBlock)
					depth += om - cm
					if depth <= 0 {
						return m
					}
				}
				return maxEnd
			}
		}
		// Non-brace statement: protect contiguous non-blank lines (capped at 15).
		limit := codeStartIdx + 15
		if limit >= n {
			limit = n - 1
		}
		end := codeStartIdx
		for k := codeStartIdx + 1; k <= limit; k++ {
			if strings.TrimSpace(lines[k]) == "" {
				break
			}
			end = k
		}
		return end
	}

	if indentBlockExtensions[ext] {
		baseIndent := leadingIndent(lines[codeStartIdx])
		trimmedStart := strings.TrimSpace(lines[codeStartIdx])
		// Strip trailing inline comment before checking for ':'.
		inBlock := false
		codeOnly, _ := splitCodeAndComment(trimmedStart, ext, &inBlock)
		if strings.HasSuffix(strings.TrimSpace(codeOnly), ":") {
			limit := codeStartIdx + 80
			if limit >= n {
				limit = n - 1
			}
			end := codeStartIdx
			for k := codeStartIdx + 1; k <= limit; k++ {
				if strings.TrimSpace(lines[k]) == "" {
					continue
				}
				if leadingIndent(lines[k]) <= baseIndent {
					break
				}
				end = k
			}
			return end
		}
		limit := codeStartIdx + 15
		if limit >= n {
			limit = n - 1
		}
		end := codeStartIdx
		for k := codeStartIdx + 1; k <= limit; k++ {
			if strings.TrimSpace(lines[k]) == "" {
				break
			}
			if leadingIndent(lines[k]) < baseIndent {
				break
			}
			end = k
		}
		return end
	}

	// Fallback for other languages: protect contiguous non-blank lines up to 5 lines.
	limit := codeStartIdx + 5
	if limit >= n {
		limit = n - 1
	}
	end := codeStartIdx
	for k := codeStartIdx + 1; k <= limit; k++ {
		if strings.TrimSpace(lines[k]) == "" {
			break
		}
		end = k
	}
	return end
}

func isLocalRuleEnabled(name string, userRules map[string]userRuleSpec) bool {
	if spec, ok := userRules[name]; ok && spec.Enabled != nil {
		return *spec.Enabled
	}
	return true
}

func matchesInlineTestLine(line, ext string) bool {
	inBlock := false
	code, _ := splitCodeAndComment(line, ext, &inBlock)
	if strings.TrimSpace(code) == "" {
		return false
	}
	switch ext {
	case ".rs":
		return rustInlineTestRe.MatchString(code)
	case ".go":
		return goInlineTestRe.MatchString(code)
	case ".py":
		return pyInlineTestRe.MatchString(code)
	case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs":
		return jsInlineTestRe.MatchString(code)
	default:
		return false
	}
}

// runLocalChecks executes all enabled Layer 1 deterministic checks over the
// collected unified diff. It makes zero network calls and reports exact
// file:line locations.
func runLocalChecks(repoRoot, revRange string, stagedOnly bool, diffText string, userRules map[string]userRuleSpec) []localFinding {
	files := parseUnifiedDiff(diffText)
	if len(files) == 0 {
		return nil
	}

	checkNonEnglish := isLocalRuleEnabled("non_english_code_or_comments", userRules)
	checkInlineTests := isLocalRuleEnabled("inline_unit_tests", userRules)
	checkInvariant := isLocalRuleEnabled("invariant_protection", userRules)

	var findings []localFinding

	for _, f := range files {
		relPath := f.displayPath()
		if relPath == "" || isNoisePath(relPath) {
			continue
		}
		ext := strings.ToLower(filepath.Ext(relPath))

		// Rule 1 & Rule 2 operate on added lines in source files.
		if !f.isDeleted && isSourceCodeFile(relPath) {
			scanEnglish := checkNonEnglish && !isI18nPath(relPath)
			scanInline := checkInlineTests && !isTestFile(relPath)

			for _, h := range f.hunks {
				inBlock := false
				for _, ln := range h.added {
					if scanEnglish {
						code, comment := splitCodeAndComment(ln.text, ext, &inBlock)
						if hasNonASCIILetter(comment) || hasNonASCIILetter(code) {
							findings = append(findings, localFinding{
								Rule:    "non_english_code_or_comments",
								File:    relPath,
								Line:    ln.line,
								Snippet: trimSnippet(ln.text),
								Hint:    localRuleHints["non_english_code_or_comments"],
							})
						}
					}
					if scanInline && matchesInlineTestLine(ln.text, ext) {
						findings = append(findings, localFinding{
							Rule:    "inline_unit_tests",
							File:    relPath,
							Line:    ln.line,
							Snippet: trimSnippet(ln.text),
							Hint:    localRuleHints["inline_unit_tests"],
						})
					}
				}
			}
		}

		// Rule 3: @invariant anti-tampering hard lock.
		if checkInvariant && !f.isNew {
			reportedSpan := map[int]bool{}

			// Trigger A: direct edit/deletion of any @invariant comment line.
			for _, h := range f.hunks {
				for _, del := range h.deleted {
					if lineHasInvariantComment(del.text, ext) {
						reportedSpan[del.line] = true
						findings = append(findings, localFinding{
							Rule:    "invariant_protection",
							File:    relPath,
							Line:    del.line,
							Snippet: trimSnippet(del.text),
							Hint:    localRuleHints["invariant_protection"],
						})
					}
				}
			}

			// Trigger B: modification/deletion inside the protected code block
			// immediately following an @invariant comment in the base revision.
			basePath := f.oldPath
			if basePath == "" || basePath == "/dev/null" {
				basePath = relPath
			}
			if baseText, ok := readBaseFile(repoRoot, revRange, stagedOnly, basePath); ok && strings.Contains(strings.ToLower(baseText), "@invariant") {
				spans := findInvariantSpans(baseText, ext)
				for _, sp := range spans {
					if reportedSpan[sp.commentLine] {
						continue
					}
					hitLine := 0
					for _, h := range f.hunks {
						for _, del := range h.deleted {
							if del.line >= sp.startLine && del.line <= sp.endLine {
								hitLine = del.line
								break
							}
						}
						if hitLine != 0 {
							break
						}
						for _, ins := range h.insertions {
							// Insertion strictly inside the protected span.
							if ins.beforeOld > sp.startLine && ins.beforeOld <= sp.endLine {
								hitLine = ins.newLine
								break
							}
						}
						if hitLine != 0 {
							break
						}
					}
					if hitLine != 0 {
						reportedSpan[sp.commentLine] = true
						findings = append(findings, localFinding{
							Rule:    "invariant_protection",
							File:    relPath,
							Line:    hitLine,
							Snippet: sp.commentText,
							Hint:    localRuleHints["invariant_protection"],
						})
					}
				}
			}
		}
	}

	return findings
}

func canonicalPathCandidates(p string) []string {
	cleaned := filepath.Clean(p)
	out := []string{filepath.ToSlash(cleaned)}
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		s := filepath.ToSlash(filepath.Clean(resolved))
		if s != out[0] {
			out = append(out, s)
		}
	}
	return out
}

func matchLocalOnlyEntry(repoSlash, rawPattern string) bool {
	pat := strings.TrimSpace(rawPattern)
	if pat == "" {
		return false
	}
	pat = expandHomePath(pat)
	patSlash := filepath.ToSlash(filepath.Clean(pat))

	// Support trailing /** recursive prefix syntax.
	if strings.HasSuffix(patSlash, "/**") {
		prefix := strings.TrimSuffix(patSlash, "/**")
		if prefix == "" {
			return false
		}
		for _, p := range canonicalPathCandidates(prefix) {
			if repoSlash == p || strings.HasPrefix(repoSlash, p+"/") {
				return true
			}
		}
		return false
	}

	// Plain directory prefix (no glob metacharacters).
	if !strings.ContainsAny(patSlash, "*?[") {
		for _, p := range canonicalPathCandidates(patSlash) {
			if repoSlash == p || strings.HasPrefix(repoSlash, p+"/") {
				return true
			}
		}
		return false
	}

	// Glob matching against repoRoot and each ancestor directory so a pattern
	// like /srv/secret/* matches both /srv/secret/repo and nested subrepos.
	cur := repoSlash
	for {
		if ok, err := filepath.Match(patSlash, cur); err == nil && ok {
			return true
		}
		idx := strings.LastIndexByte(cur, '/')
		if idx <= 0 {
			break
		}
		cur = cur[:idx]
	}
	return false
}

// matchesLocalOnlyPaths returns true when repoRoot matches any configured
// privacy-isolated path prefix or glob in config.toml.
func matchesLocalOnlyPaths(repoRoot string, patterns []string) bool {
	if repoRoot == "" || len(patterns) == 0 {
		return false
	}
	repoCandidates := canonicalPathCandidates(repoRoot)
	for _, pat := range patterns {
		for _, repoSlash := range repoCandidates {
			if matchLocalOnlyEntry(repoSlash, pat) {
				return true
			}
		}
	}
	return false
}
