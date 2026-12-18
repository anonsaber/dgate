package dgate

import (
	"path/filepath"
	"regexp"
	"strconv"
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
	hunkHeaderRe         = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)
	invariantDirectiveRe = regexp.MustCompile(`(?i)^\s*@invariant(?:\([^)]*\))?(?:\s*[:\-]|\s|$)`)
	rustInlineTestRe     = regexp.MustCompile(`^\s*(?:#\[\s*cfg\s*\(\s*test\s*\)\s*\]|(?:pub\s+)?mod\s+tests?\b)`)
	goInlineTestRe       = regexp.MustCompile(`^\s*func\s+Test[A-Z0-9_][A-Za-z0-9_]*\s*\([^)]*\*testing\.T\b`)
	pyInlineTestRe       = regexp.MustCompile(`^\s*(?:class\s+Test[A-Za-z0-9_]*\s*\([^)]*unittest\.TestCase|@pytest\.mark\.|def\s+test_[A-Za-z0-9_]*\s*\(\s*(?:self\b|tmp_path\b|monkeypatch\b|capsys\b|capfd\b)|.*unittest\.main\s*\()`)
	jsInlineTestRe       = regexp.MustCompile(`(?:import\.meta\.vitest|(?:^|[{;])\s*(?:describe|test|it)\s*\(\s*['"\x60])`)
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

func scanQuotedToken(s string) (token, rest string, ok bool) {
	if len(s) == 0 || s[0] != '"' {
		return "", s, false
	}
	escaped := false
	for i := 1; i < len(s); i++ {
		if escaped {
			escaped = false
			continue
		}
		if s[i] == '\\' {
			escaped = true
			continue
		}
		if s[i] == '"' {
			return s[:i+1], s[i+1:], true
		}
	}
	return s, "", true
}

func unquoteGitPath(p string) string {
	p = strings.TrimRight(p, "\r")
	if strings.HasPrefix(p, `"`) {
		if tok, _, ok := scanQuotedToken(p); ok {
			p = tok
		}
		if unq, err := strconv.Unquote(p); err == nil {
			return unq
		}
		return strings.Trim(p, `"`)
	}
	return p
}

func stripDiffPrefix(p string) string {
	p = strings.TrimSpace(p)
	if strings.HasPrefix(p, `"`) {
		p = unquoteGitPath(p)
	} else {
		if idx := strings.IndexByte(p, '\t'); idx >= 0 {
			p = p[:idx]
		}
	}
	if p == "/dev/null" {
		return "/dev/null"
	}
	if strings.HasPrefix(p, "a/") || strings.HasPrefix(p, "b/") {
		return p[2:]
	}
	return p
}

// parseDiffGitHeader extracts oldPath and newPath from a `diff --git ...` line,
// handling filenames containing spaces and git C-quoted paths.
func parseDiffGitHeader(raw string) (string, string) {
	rest := strings.TrimSpace(strings.TrimPrefix(raw, "diff --git "))
	if rest == "" {
		return "", ""
	}
	// Quoted first token (e.g. `"a/my file.go" "b/my file.go"` or `"a/foo" b/bar`).
	if strings.HasPrefix(rest, `"`) {
		if first, after, ok := scanQuotedToken(rest); ok {
			return stripDiffPrefix(first), stripDiffPrefix(after)
		}
	}
	// Fast exact match for symmetric non-rename headers `a/<p> b/<p>` (including
	// paths containing spaces or even `" b/"`): stripping leading `a/` leaves
	// `<p> b/<p>` whose middle 3 bytes are `" b/"` and whose two halves match.
	if strings.HasPrefix(rest, "a/") {
		afterA := rest[2:]
		if len(afterA) >= 5 && (len(afterA)-3)%2 == 0 {
			half := (len(afterA) - 3) / 2
			if half > 0 && afterA[half:half+3] == " b/" && afterA[:half] == afterA[half+3:] {
				p := afterA[:half]
				return p, p
			}
		}
	}
	// Unquoted first token + quoted second token: `a/old name "b/new \"name\""`.
	if idx := strings.Index(rest, ` "b/`); idx >= 0 {
		return stripDiffPrefix(rest[:idx]), stripDiffPrefix(rest[idx+1:])
	}
	// Unquoted rename/different paths with spaces: `a/old name b/new name`.
	if idx := strings.Index(rest, " b/"); idx >= 0 {
		return stripDiffPrefix(rest[:idx]), stripDiffPrefix(rest[idx+1:])
	}
	parts := strings.Fields(rest)
	if len(parts) >= 2 {
		return stripDiffPrefix(parts[0]), stripDiffPrefix(parts[1])
	}
	return "", ""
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
			curFile.oldPath, curFile.newPath = parseDiffGitHeader(raw)
			continue
		}
		if curFile == nil {
			continue
		}
		if strings.HasPrefix(raw, "rename from ") && curHunk == nil {
			curFile.oldPath = unquoteGitPath(strings.TrimPrefix(raw, "rename from "))
			continue
		}
		if strings.HasPrefix(raw, "rename to ") && curHunk == nil {
			curFile.newPath = unquoteGitPath(strings.TrimPrefix(raw, "rename to "))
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
		return truncateUTF8(t, 117) + "..."
	}
	return t
}

// commentLanguagePolicy is the resolved allowlist for the
// non_english_code_or_comments rule. The zero value is the historical
// English-only behavior: ASCII letters, isolated Greek math symbols, and up
// to two words with non-ASCII Latin letters are tolerated; every other
// letter blocks. comment_languages adds whole scripts (han, hiragana, katakana,
// hangul, or the cjk shorthand for all four; zh/ja/ko are accepted aliases,
// with ja/japanese including Han/Kanji alongside Hiragana and Katakana).
// Punctuation never blocked historically, so both widths are allowed by
// default; punctuation_widths narrows that when explicitly set (for example
// ["halfwidth"] blocks fullwidth punctuation such as 。，：；).
type commentLanguagePolicy struct {
	han            bool
	hiragana       bool
	katakana       bool
	hangul         bool
	allowFullwidth bool
	allowHalfwidth bool
	punctuationSet bool
}

func commentPolicyFromSpec(spec userRuleSpec) commentLanguagePolicy {
	pol := commentLanguagePolicy{allowFullwidth: true, allowHalfwidth: true}
	for _, raw := range spec.CommentLanguages {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "cjk":
			pol.han, pol.hiragana, pol.katakana, pol.hangul = true, true, true, true
		case "han", "zh", "chinese":
			pol.han = true
		case "hiragana":
			pol.hiragana = true
		case "katakana":
			pol.katakana = true
		case "ja", "japanese":
			pol.han, pol.hiragana, pol.katakana = true, true, true
		case "hangul", "ko", "korean":
			pol.hangul = true
		}
	}
	if len(spec.PunctuationWidths) > 0 {
		allowFull, allowHalf := false, false
		for _, raw := range spec.PunctuationWidths {
			switch strings.ToLower(strings.TrimSpace(raw)) {
			case "fullwidth", "full":
				allowFull = true
			case "halfwidth", "half":
				allowHalf = true
			case "both":
				allowFull, allowHalf = true, true
			}
		}
		if allowFull || allowHalf {
			pol.allowFullwidth = allowFull
			pol.allowHalfwidth = allowHalf
			pol.punctuationSet = true
		}
	}
	return pol
}

func (pol commentLanguagePolicy) hasCustomLanguages() bool {
	return pol.han || pol.hiragana || pol.katakana || pol.hangul
}

func (pol commentLanguagePolicy) allowedLanguagesSummary() string {
	if pol.han && pol.hiragana && pol.katakana && pol.hangul {
		return "English, CJK"
	}
	parts := []string{"English"}
	if pol.han {
		parts = append(parts, "Han")
	}
	if pol.hiragana {
		parts = append(parts, "Hiragana")
	}
	if pol.katakana {
		parts = append(parts, "Katakana")
	}
	if pol.hangul {
		parts = append(parts, "Hangul")
	}
	return strings.Join(parts, ", ")
}

func (pol commentLanguagePolicy) findingHint(customHint string, punctBlocked, scriptBlocked bool) string {
	if h := strings.TrimSpace(customHint); h != "" {
		return h
	}
	if !pol.hasCustomLanguages() && !pol.punctuationSet {
		return localRuleHints["non_english_code_or_comments"]
	}
	if punctBlocked && !scriptBlocked {
		switch {
		case pol.allowHalfwidth && !pol.allowFullwidth:
			return "Use halfwidth (ASCII) punctuation in comments (fullwidth punctuation is disallowed by punctuation_widths)."
		case pol.allowFullwidth && !pol.allowHalfwidth:
			return "Use fullwidth punctuation in comments (halfwidth punctuation is disallowed by punctuation_widths)."
		default:
			return "Use only allowed punctuation widths in comments."
		}
	}
	allowed := pol.allowedLanguagesSummary()
	if punctBlocked {
		return "Keep source code identifiers and comments within the configured comment_languages (" + allowed + ") and punctuation_widths policy."
	}
	return "Keep source code identifiers and comments within the configured comment_languages (" + allowed + ")."
}

// isAllowedScriptLetter reports whether r belongs to a script the policy
// explicitly allows in comments and identifiers.
func (pol commentLanguagePolicy) isAllowedScriptLetter(r rune) bool {
	switch {
	case pol.han && unicode.Is(unicode.Han, r):
		return true
	case pol.hiragana && unicode.Is(unicode.Hiragana, r):
		return true
	case pol.katakana && (unicode.Is(unicode.Katakana, r) || (r >= 0xFF66 && r <= 0xFF9F)):
		return true
	case (pol.hiragana || pol.katakana) && r == 0x30FC:
		// Katakana-Hiragana prolonged sound mark (U+30FC) is a modifier letter in
		// Unicode Script=Common, used in everyday Japanese loanwords.
		return true
	case (pol.han || pol.hiragana || pol.katakana) && r == 0x3006:
		// Ideographic closing mark (U+3006) is a letter in Unicode Script=Common.
		return true
	case pol.hangul && unicode.Is(unicode.Hangul, r):
		return true
	}
	return false
}

// punctuationWidth classifies punctuation runes as "fullwidth" or
// "halfwidth", returning "" for anything else. CJK punctuation
// (U+3001..U+303F punctuation/symbols, U+30A0/U+30FB katakana punctuation),
// fullwidth forms (U+FF01..U+FF60 punctuation/symbols), and general
// punctuation (quotes, dashes, ellipsis) count as fullwidth; ASCII
// punctuation and halfwidth ideographic punctuation (U+FF61..U+FF65)
// count as halfwidth.
func punctuationWidth(r rune) string {
	switch {
	case r >= 0xFF61 && r <= 0xFF65:
		return "halfwidth"
	case r >= 0x3001 && r <= 0x303F:
		if unicode.IsPunct(r) || unicode.IsSymbol(r) {
			return "fullwidth"
		}
	case r == 0x30A0 || r == 0x30FB:
		return "fullwidth"
	case r >= 0xFF01 && r <= 0xFF60:
		if unicode.IsPunct(r) || unicode.IsSymbol(r) {
			return "fullwidth"
		}
	case r >= 0x2010 && r <= 0x205E:
		if unicode.IsPunct(r) {
			return "fullwidth"
		}
	case r < 0x80 && unicode.IsPunct(r):
		return "halfwidth"
	}
	return ""
}

func (pol commentLanguagePolicy) hasDisallowedPunctuation(s string) bool {
	if !pol.punctuationSet {
		return false
	}
	for _, r := range s {
		switch punctuationWidth(r) {
		case "fullwidth":
			if !pol.allowFullwidth {
				return true
			}
		case "halfwidth":
			if !pol.allowHalfwidth {
				return true
			}
		}
	}
	return false
}

func hasNonASCIILetter(s string) bool {
	return commentLanguagePolicy{}.hasDisallowedCodeLetter(s)
}

// hasDisallowedCodeLetter checks identifier/code text for letters outside
// ASCII and the policy's allowed scripts.
func (pol commentLanguagePolicy) hasDisallowedCodeLetter(s string) bool {
	for _, r := range s {
		if r > 0x7F && unicode.IsLetter(r) && !pol.isAllowedScriptLetter(r) {
			return true
		}
	}
	return false
}

func hasNonEnglishComment(s string) bool {
	return commentLanguagePolicy{}.hasDisallowedComment(s)
}

// hasDisallowedComment checks comment text against the policy while
// tolerating isolated Greek math symbols (e.g. alpha, delta) and up to two
// words containing non-ASCII Latin letters (e.g. accented loanwords/names)
// on a comment line. Letters in explicitly allowed scripts pass, as does
// punctuation of an allowed width.
func (pol commentLanguagePolicy) hasDisallowedComment(s string) bool {
	return pol.hasDisallowedPunctuation(s) || pol.hasDisallowedCommentLetters(s)
}

func (pol commentLanguagePolicy) hasDisallowedCommentLetters(s string) bool {
	greekRun := 0
	nonASCIILatinWords := 0
	wordHasNonASCIILatin := false
	for _, r := range s {
		if !unicode.IsLetter(r) {
			greekRun = 0
			if !unicode.IsMark(r) {
				wordHasNonASCIILatin = false
			}
			continue
		}
		if r <= 0x7F {
			greekRun = 0
			continue
		}
		if pol.isAllowedScriptLetter(r) {
			greekRun = 0
			continue
		}
		if unicode.Is(unicode.Greek, r) {
			greekRun++
			if greekRun >= 2 {
				return true
			}
			continue
		}
		greekRun = 0
		if unicode.Is(unicode.Latin, r) {
			if !wordHasNonASCIILatin {
				wordHasNonASCIILatin = true
				nonASCIILatinWords++
				if nonASCIILatinWords >= 3 {
					return true
				}
			}
			continue
		}
		// Any other non-Latin, non-Greek letter (Cyrillic, Arabic, Hebrew,
		// Thai, Devanagari, or a CJK script not in the allowlist) blocks.
		return true
	}
	return false
}

// lineScanState carries multi-line comment and string-literal state across
// consecutive lines in a hunk or file.
type lineScanState struct {
	inBlockComment    bool
	inRawBacktick     bool
	inTripleQuote     string // `"""` or `'''` when inside a Python triple-quoted literal
	tripleIsDocstring bool
	knownFileContext  bool // true when initialized from full-file scan up to current line
}

func isPythonDocstringPrefix(before string) bool {
	t := strings.TrimSpace(before)
	switch strings.ToLower(t) {
	case "", "r", "u", "ru", "ur":
		return true
	default:
		return false
	}
}

// splitCodeAndComment separates a single source line into code (with quoted
// string literals stripped so localized UI copy does not false-positive) and
// comment text (including Python triple-quoted docstrings). Multi-line block
// comments, Go/JS backtick strings, and Python triple-quoted strings are
// tracked via state.
func splitCodeAndComment(line, ext string, state *lineScanState) (string, string) {
	useHash := hashCommentExtensions[ext]
	useDash := dashCommentExtensions[ext]
	useSlash := !useHash && ext != ".lua"
	isRust := ext == ".rs"
	isPython := ext == ".py"

	var codeBuf strings.Builder
	var commentBuf strings.Builder

	// Continue an open Python triple-quoted literal from an earlier line.
	if state.inTripleQuote != "" {
		delim := state.inTripleQuote
		if end := strings.Index(line, delim); end >= 0 {
			if state.tripleIsDocstring {
				commentBuf.WriteString(line[:end])
			}
			state.inTripleQuote = ""
			state.tripleIsDocstring = false
			line = line[end+3:]
		} else {
			if state.tripleIsDocstring {
				commentBuf.WriteString(line)
			}
			return "", commentBuf.String()
		}
	}

	// Continue an open multi-line backtick string literal (Go/JS/TS).
	if state.inRawBacktick {
		if end := strings.IndexByte(line, '`'); end >= 0 {
			state.inRawBacktick = false
			line = line[end+1:]
		} else {
			return "", ""
		}
	}

	// Continue an open C-style block comment.
	if state.inBlockComment {
		if end := strings.Index(line, "*/"); end >= 0 {
			commentBuf.WriteString(line[:end])
			state.inBlockComment = false
			line = line[end+2:]
		} else {
			commentBuf.WriteString(line)
			return "", commentBuf.String()
		}
	}

	// Fallback heuristic when full-file context is unavailable: lines that
	// begin with `*` inside a multi-line C-style docblock whose opening `/*`
	// sits outside the diff hunk are treated as comments. When full-file
	// context IS known, inBlockComment tracks block comments accurately so
	// pointer dereference / multiplication lines are not misclassified.
	if !state.knownFileContext {
		trimmed := strings.TrimSpace(line)
		if useSlash && (strings.HasPrefix(trimmed, "* ") || trimmed == "*" || strings.HasPrefix(trimmed, "*/")) {
			return "", line
		}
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

		// Python triple-quoted strings (""" or '''): standalone statements are
		// treated as docstrings (commentBuf) while value expressions are
		// stripped as string literals.
		if isPython && i+2 < len(line) && ((ch == '"' && line[i+1] == '"' && line[i+2] == '"') || (ch == '\'' && line[i+1] == '\'' && line[i+2] == '\'')) {
			delim := line[i : i+3]
			isDoc := isPythonDocstringPrefix(line[:i])
			rest := line[i+3:]
			if end := strings.Index(rest, delim); end >= 0 {
				if isDoc {
					commentBuf.WriteString(rest[:end])
					commentBuf.WriteByte(' ')
				} else {
					codeBuf.WriteByte(' ')
				}
				i = i + 3 + end + 2
				continue
			}
			if isDoc {
				commentBuf.WriteString(rest)
			}
			state.inTripleQuote = delim
			state.tripleIsDocstring = isDoc
			break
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
			state.inBlockComment = true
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

		// Backtick raw string literal (may span multiple lines in Go/JS/TS).
		if ch == '`' {
			rest := line[i+1:]
			if end := strings.IndexByte(rest, '`'); end >= 0 {
				codeBuf.WriteString("``")
				i = i + 1 + end
				continue
			}
			codeBuf.WriteString("``")
			state.inRawBacktick = true
			break
		}

		// Double-quoted string literal.
		if ch == '"' {
			inQuote = ch
			codeBuf.WriteString(`""`)
			continue
		}

		// Single-quoted string or char literal.
		if ch == '\'' {
			if isRust {
				if i+2 < len(line) && line[i+2] == '\'' && line[i+1] != '\\' {
					i += 2
					codeBuf.WriteString("''")
					continue
				}
				if i+3 < len(line) && line[i+1] == '\\' && line[i+3] == '\'' {
					i += 3
					codeBuf.WriteString("''")
					continue
				}
				codeBuf.WriteByte(ch)
				continue
			}
			inQuote = ch
			codeBuf.WriteString("''")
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
	return strings.HasPrefix(t, "//") || strings.HasPrefix(t, "/*") || strings.HasPrefix(t, "*")
}

func lineHasInvariantComment(line, ext string) bool {
	if docExtensions[ext] {
		return false
	}
	if !strings.Contains(strings.ToLower(line), "@invariant") {
		return false
	}
	var st lineScanState
	_, comment := splitCodeAndComment(line, ext, &st)
	// Strip leading `*` from C-style docblock continuation lines (`* @invariant: ...`).
	trimmed := strings.TrimSpace(comment)
	if strings.HasPrefix(trimmed, "*") {
		trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "*"))
	}
	return invariantDirectiveRe.MatchString(trimmed)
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

// findInvariantSpans scans a base-revision file for @invariant comments and
// computes the 1-based inclusive line span [startLine, endLine] covering the
// comment block and its immediately protected code block.
func findInvariantSpans(baseText, ext string) []invariantSpan {
	if docExtensions[ext] {
		return nil
	}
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

// maxInvariantBlockLines caps how many lines a single @invariant brace or
// indent block can protect. This is an intentional guardrail so an unbalanced
// brace or malformed indentation cannot accidentally lock an entire file.
const maxInvariantBlockLines = 80

func computeProtectedEndIdx(lines []string, codeStartIdx int, ext string) int {
	n := len(lines)

	if braceBlockExtensions[ext] {
		// Look ahead across multi-line signatures (up to 12 lines) for the
		// block's opening brace, ignoring `{}` that appear inside `(...)`
		// parameter lists (e.g. Go `opt struct{}`, TS `opts: { a: bool }`,
		// JS `opts = {}`).
		maxHeader := codeStartIdx + 12
		if maxHeader >= n {
			maxHeader = n - 1
		}
		maxEnd := codeStartIdx + maxInvariantBlockLines
		if maxEnd >= n {
			maxEnd = n - 1
		}

		var st lineScanState
		parenDepth := 0
		braceDepth := 0
		opened := false

		for k := codeStartIdx; k <= maxEnd; k++ {
			if !opened && k > maxHeader {
				break
			}
			if !opened && k > codeStartIdx && parenDepth == 0 && strings.TrimSpace(lines[k]) == "" {
				break
			}
			code, _ := splitCodeAndComment(lines[k], ext, &st)
			for i := 0; i < len(code); i++ {
				switch code[i] {
				case '(':
					if !opened {
						parenDepth++
					}
				case ')':
					if !opened && parenDepth > 0 {
						parenDepth--
					}
				case '{':
					if opened || parenDepth == 0 {
						opened = true
						braceDepth++
					}
				case '}':
					if opened {
						braceDepth--
						if braceDepth <= 0 {
							return k
						}
					}
				}
			}
		}
		if opened {
			return maxEnd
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
		var st lineScanState
		codeOnly, _ := splitCodeAndComment(trimmedStart, ext, &st)
		if strings.HasSuffix(strings.TrimSpace(codeOnly), ":") {
			limit := codeStartIdx + maxInvariantBlockLines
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

func matchesInlineTestCode(code, ext string) bool {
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
// collected unified diff, resolving optional per-file [[paths]] overrides from
// .dgate/project.toml. It makes zero network calls and reports exact file:line
// locations.
func runLocalChecks(repoRoot, revRange string, stagedOnly bool, diffText string, repoRules map[string]userRuleSpec, projectPaths []projectPathRule) []localFinding {
	files := parseUnifiedDiff(diffText)
	if len(files) == 0 {
		return nil
	}

	var findings []localFinding

	for _, f := range files {
		relPath := f.displayPath()
		if relPath == "" || isNoisePath(relPath) {
			continue
		}
		ext := strings.ToLower(filepath.Ext(relPath))
		fileRules := resolveFileLocalRules(relPath, repoRules, projectPaths)
		checkNonEnglish := isLocalRuleEnabled("non_english_code_or_comments", fileRules)
		commentPolicy := commentPolicyFromSpec(fileRules["non_english_code_or_comments"])
		checkInlineTests := isLocalRuleEnabled("inline_unit_tests", fileRules)
		checkInvariant := isLocalRuleEnabled("invariant_protection", fileRules)

		// Rule 1 & Rule 2 operate on added lines in source files. When the
		// target file is available, initialize scan state from line 1 up to
		// each added line so multi-line comments and raw strings remain
		// accurate across hunks; fall back cleanly to per-hunk state otherwise.
		if !f.isDeleted && isSourceCodeFile(relPath) {
			scanEnglish := checkNonEnglish && !isI18nPath(relPath)
			scanInline := checkInlineTests && !isTestFile(relPath)

			targetLines, hasTarget := readTargetFile(repoRoot, revRange, stagedOnly, relPath)
			fileState := lineScanState{knownFileContext: hasTarget}
			scannedLine := 0

			for _, h := range f.hunks {
				var hunkState lineScanState
				for _, ln := range h.added {
					var code, comment string
					if hasTarget && ln.line >= 1 && ln.line <= len(targetLines) {
						if ln.line <= scannedLine {
							fileState = lineScanState{knownFileContext: true}
							scannedLine = 0
						}
						for scannedLine < ln.line-1 {
							splitCodeAndComment(targetLines[scannedLine], ext, &fileState)
							scannedLine++
						}
						code, comment = splitCodeAndComment(ln.text, ext, &fileState)
						scannedLine = ln.line
					} else {
						code, comment = splitCodeAndComment(ln.text, ext, &hunkState)
					}
					if scanEnglish {
						punctBlocked := commentPolicy.hasDisallowedPunctuation(comment)
						scriptBlocked := commentPolicy.hasDisallowedCommentLetters(comment) || commentPolicy.hasDisallowedCodeLetter(code)
						if punctBlocked || scriptBlocked {
							findings = append(findings, localFinding{
								Rule:    "non_english_code_or_comments",
								File:    relPath,
								Line:    ln.line,
								Snippet: trimSnippet(ln.text),
								Hint:    commentPolicy.findingHint(fileRules["non_english_code_or_comments"].Hint, punctBlocked, scriptBlocked),
							})
						}
					}
					if scanInline && matchesInlineTestCode(code, ext) {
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

		// Rule 3: @invariant anti-tampering hard lock (skip doc files such as Markdown).
		if checkInvariant && !f.isNew && !docExtensions[ext] {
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

// expandGlobPatternCandidates resolves symlinks on the static parent prefix
// before the first glob metacharacter so patterns like ~/work/* or
// /tmp/secret/* match repos whose git toplevel resolves symlinks.
func expandGlobPatternCandidates(patSlash string) []string {
	out := []string{patSlash}
	metaIdx := strings.IndexAny(patSlash, "*?[")
	if metaIdx < 0 {
		return out
	}
	slashIdx := strings.LastIndexByte(patSlash[:metaIdx], '/')
	if slashIdx <= 0 {
		return out
	}
	staticPrefix := patSlash[:slashIdx]
	globSuffix := patSlash[slashIdx+1:]
	for _, cand := range canonicalPathCandidates(filepath.FromSlash(staticPrefix)) {
		rebuilt := cand + "/" + globSuffix
		if rebuilt != patSlash {
			out = append(out, rebuilt)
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

	// Support trailing /** recursive prefix syntax when the prefix itself has no
	// glob metacharacters (patterns like ~/work/**/private/** fall through to
	// segment-aware glob matching below).
	if strings.HasSuffix(patSlash, "/**") {
		prefix := strings.TrimSuffix(patSlash, "/**")
		if prefix == "" {
			return false
		}
		if !strings.ContainsAny(prefix, "*?[") {
			for _, p := range canonicalPathCandidates(prefix) {
				if repoSlash == p || strings.HasPrefix(repoSlash, p+"/") {
					return true
				}
			}
			return false
		}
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

	// Segment-aware glob matching (supporting single-level * and recursive **)
	// against repoRoot and each ancestor directory, with symlink resolution on
	// the pattern's static parent prefix.
	for _, patCand := range expandGlobPatternCandidates(patSlash) {
		patSegs := strings.Split(patCand, "/")
		cur := repoSlash
		for {
			if matchGlobSegments(strings.Split(cur, "/"), patSegs) {
				return true
			}
			idx := strings.LastIndexByte(cur, '/')
			if idx <= 0 {
				break
			}
			cur = cur[:idx]
		}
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
