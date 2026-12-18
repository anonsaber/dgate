package dgate

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	charsPerToken            = 2.4
	defaultGitTimeout        = 30 * time.Second
	maxTargetFileBytes int64 = 512 << 10 // 512 KiB defensive cap for Layer 1 context scanning
)

// diffPathChunkSize bounds the number of path arguments passed to a single
// `git diff -- <paths...>` invocation so huge commits never hit ARG_MAX / E2BIG.
var diffPathChunkSize = 200

var noiseFileNames = map[string]bool{
	"package-lock.json": true,
	"yarn.lock":         true,
	"pnpm-lock.yaml":    true,
	"Cargo.lock":        true,
	"poetry.lock":       true,
	"uv.lock":           true,
	"go.sum":            true,
	"composer.lock":     true,
	"Gemfile.lock":      true,
}

var noiseDirParts = map[string]bool{
	".git":         true,
	"node_modules": true,
	"dist":         true,
	"build":        true,
	"target":       true,
	"vendor":       true,
	".venv":        true,
	"venv":         true,
	"__pycache__":  true,
	".next":        true,
	".nuxt":        true,
	"coverage":     true,
}

var noiseSuffixes = []string{
	".min.js", ".min.css", ".map", ".png", ".jpg", ".jpeg", ".gif", ".webp",
	".ico", ".pdf", ".zip", ".tar", ".gz", ".pcap", ".pcapng", ".bin",
	".exe", ".dll", ".so", ".dylib", ".wasm",
}

var docDirs = map[string]bool{
	"docs": true, "doc": true, "spec": true, "specs": true,
	"kb": true, "adr": true, "adrs": true, "rfc": true, "rfcs": true, "design": true,
}

var docRootNames = map[string]bool{
	"readme.md":       true,
	"architecture.md": true,
	"design.md":       true,
	"spec.md":         true,
	"acceptance.md":   true,
	"protocol.md":     true,
	"contributing.md": true,
	"security.md":     true,
}

var docExtensions = map[string]bool{
	".md": true, ".markdown": true, ".txt": true, ".rst": true,
}

var stopWords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "from": true,
	"that": true, "this": true, "into": true, "return": true, "true": true,
	"false": true, "none": true, "null": true, "self": true, "init": true,
	"main": true, "test": true, "tests": true, "src": true, "lib": true,
	"pkg": true, "cmd": true, "internal": true, "index": true, "utils": true,
	"common": true, "import": true, "export": true, "const": true, "let": true,
	"var": true, "def": true, "class": true, "func": true, "function": true,
	"struct": true, "enum": true, "type": true, "pub": true, "public": true,
	"private": true, "async": true, "await": true, "if": true, "else": true,
	"elif": true, "while": true, "break": true, "continue": true,
}

var (
	pathSplitRe = regexp.MustCompile(`[^a-zA-Z0-9_]+`)
	identRe     = regexp.MustCompile(`[A-Za-z][A-Za-z0-9_]{2,}`)
	headingRe   = regexp.MustCompile(`(?m)^#{1,3}\s+`)
)

func estimateTokens(text string) int {
	if text == "" {
		return 0
	}
	est := int(float64(len(text)) / charsPerToken)
	if est < 1 {
		return 1
	}
	return est
}

func truncateToTokens(text string, maxTokens int) string {
	if maxTokens <= 0 {
		return ""
	}
	maxChars := int(float64(maxTokens) * charsPerToken)
	if len(text) <= maxChars {
		return text
	}
	suffix := "\n... [truncated to fit token budget]\n"
	keep := maxChars - len(suffix)
	if keep < 0 {
		keep = 0
	}
	return truncateUTF8(text, keep) + suffix
}

func runGit(repo string, args ...string) (int, string, string) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = repo
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			if stderr.Len() == 0 {
				stderr.WriteString("git command timed out")
			}
			return 1, stdout.String(), stderr.String()
		}
		if exitErr, ok := err.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else {
			code = 1
		}
	}
	return code, stdout.String(), stderr.String()
}

func isNoisePath(relPath string) bool {
	cleaned := filepath.ToSlash(relPath)
	parts := strings.Split(cleaned, "/")
	for _, part := range parts {
		if noiseDirParts[part] {
			return true
		}
	}
	base := parts[len(parts)-1]
	if noiseFileNames[base] {
		return true
	}
	lower := strings.ToLower(base)
	for _, sfx := range noiseSuffixes {
		if strings.HasSuffix(lower, sfx) {
			return true
		}
	}
	return false
}

func resolveGitRootAndDir(repoArg string) (string, string, error) {
	start, err := filepath.Abs(repoArg)
	if err != nil {
		return "", "", err
	}
	rc, out, stderr := runGit(start, "rev-parse", "--show-toplevel")
	if rc != 0 {
		return "", "", fmt.Errorf("not a git repository: %s (%s)", start, strings.TrimSpace(stderr))
	}
	root := filepath.Clean(strings.TrimSpace(out))
	rc2, out2, stderr2 := runGit(root, "rev-parse", "--git-dir")
	if rc2 != 0 {
		return "", "", fmt.Errorf("failed to locate .git dir: %s", strings.TrimSpace(stderr2))
	}
	gitDir := strings.TrimSpace(out2)
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(root, gitDir)
	}
	return root, filepath.Clean(gitDir), nil
}

func splitNonEmptyLines(s string) []string {
	raw := strings.Split(s, "\n")
	out := make([]string, 0, len(raw))
	for _, line := range raw {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func collectDiff(repo, revRange string, stagedOnly bool) (string, []string, error) {
	var baseArgs []string
	switch {
	case revRange != "":
		baseArgs = []string{"diff", "--no-color", "--unified=3", revRange}
	case stagedOnly:
		baseArgs = []string{"diff", "--no-color", "--unified=3", "--cached"}
	default:
		rcHead, _, _ := runGit(repo, "rev-parse", "--verify", "HEAD")
		if rcHead == 0 {
			baseArgs = []string{"diff", "--no-color", "--unified=3", "HEAD"}
		} else {
			baseArgs = []string{"diff", "--no-color", "--unified=3", "--cached"}
		}
	}

	nameArgs := append(append([]string{}, baseArgs...), "--name-only")
	rcNames, namesOut, errNames := runGit(repo, nameArgs...)
	if rcNames != 0 {
		return "", nil, fmt.Errorf("git diff failed: %s", strings.TrimSpace(errNames))
	}

	allNames := splitNonEmptyLines(namesOut)
	var keptFiles []string
	for _, f := range allNames {
		if !isNoisePath(f) {
			keptFiles = append(keptFiles, f)
		}
	}

	var diffParts []string
	if len(keptFiles) > 0 {
		chunkSize := diffPathChunkSize
		if chunkSize <= 0 {
			chunkSize = 200
		}
		if len(keptFiles) == len(allNames) && len(keptFiles) > chunkSize {
			// No noise files to exclude; run git diff directly without a huge path list.
			rcDiff, diffOut, errDiff := runGit(repo, baseArgs...)
			if rcDiff != 0 {
				return "", nil, fmt.Errorf("git diff failed: %s", strings.TrimSpace(errDiff))
			}
			if strings.TrimSpace(diffOut) != "" {
				diffParts = append(diffParts, strings.TrimSpace(diffOut))
			}
		} else {
			for start := 0; start < len(keptFiles); start += chunkSize {
				end := start + chunkSize
				if end > len(keptFiles) {
					end = len(keptFiles)
				}
				diffArgs := make([]string, 0, len(baseArgs)+1+(end-start))
				diffArgs = append(diffArgs, baseArgs...)
				diffArgs = append(diffArgs, "--")
				diffArgs = append(diffArgs, keptFiles[start:end]...)
				rcDiff, diffOut, errDiff := runGit(repo, diffArgs...)
				if rcDiff != 0 {
					return "", nil, fmt.Errorf("git diff failed: %s", strings.TrimSpace(errDiff))
				}
				if strings.TrimSpace(diffOut) != "" {
					diffParts = append(diffParts, strings.TrimSpace(diffOut))
				}
			}
		}
	}

	if revRange == "" && !stagedOnly {
		rcU, uOut, _ := runGit(repo, "ls-files", "--others", "--exclude-standard")
		if rcU == 0 {
			for _, rel := range splitNonEmptyLines(uOut) {
				if isNoisePath(rel) {
					continue
				}
				full := filepath.Join(repo, filepath.FromSlash(rel))
				info, err := os.Stat(full)
				if err != nil || info.IsDir() || info.Size() == 0 || info.Size() > 32768 {
					continue
				}
				raw, err := os.ReadFile(full)
				if err != nil || bytes.IndexByte(raw, 0) >= 0 {
					continue
				}
				keptFiles = append(keptFiles, rel)
				content := strings.TrimSuffix(string(raw), "\n")
				lines := strings.Split(content, "\n")
				var b strings.Builder
				fmt.Fprintf(&b, "diff --git a/%s b/%s\nnew file\n--- /dev/null\n+++ b/%s\n@@ -0,0 +1,%d @@\n", rel, rel, rel, len(lines))
				for _, ln := range lines {
					b.WriteByte('+')
					b.WriteString(ln)
					b.WriteByte('\n')
				}
				diffParts = append(diffParts, strings.TrimRight(b.String(), "\n"))
			}
		}
	}

	seen := map[string]bool{}
	unique := make([]string, 0, len(keptFiles))
	for _, f := range keptFiles {
		if !seen[f] {
			seen[f] = true
			unique = append(unique, f)
		}
	}
	return strings.TrimSpace(strings.Join(diffParts, "\n\n")), unique, nil
}

func extractKeywords(changedFiles []string, diffText string) map[string]bool {
	tokens := map[string]bool{}
	for _, p := range changedFiles {
		for _, part := range pathSplitRe.Split(p, -1) {
			low := strings.ToLower(part)
			if len(low) >= 3 && !stopWords[low] {
				tokens[low] = true
			}
		}
	}
	for _, line := range strings.Split(diffText, "\n") {
		if !(strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-") || strings.HasPrefix(line, "@@")) {
			continue
		}
		if strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") {
			continue
		}
		for _, w := range identRe.FindAllString(line, -1) {
			low := strings.ToLower(w)
			if !stopWords[low] {
				tokens[low] = true
			}
			if len(tokens) >= 120 {
				return tokens
			}
		}
	}
	return tokens
}

func discoverDocFiles(repo string) []string {
	rc, out, _ := runGit(repo, "ls-files")
	if rc != 0 {
		return nil
	}
	var docs []string
	for _, rel := range splitNonEmptyLines(out) {
		if isNoisePath(rel) {
			continue
		}
		ext := strings.ToLower(filepath.Ext(rel))
		if !docExtensions[ext] {
			continue
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		isRootDoc := len(parts) == 1 && docRootNames[strings.ToLower(parts[0])]
		inDocDir := false
		for _, dirPart := range parts[:len(parts)-1] {
			if docDirs[strings.ToLower(dirPart)] {
				inDocDir = true
				break
			}
		}
		if isRootDoc || inDocDir {
			full := filepath.Join(repo, filepath.FromSlash(rel))
			if info, err := os.Stat(full); err == nil && !info.IsDir() {
				docs = append(docs, rel)
			}
		}
	}
	return docs
}

func splitMarkdownSections(text string) []string {
	locs := headingRe.FindAllStringIndex(text, -1)
	if len(locs) == 0 {
		return []string{text}
	}
	var sections []string
	if locs[0][0] > 0 {
		sections = append(sections, text[:locs[0][0]])
	}
	for i, loc := range locs {
		end := len(text)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		sections = append(sections, text[loc[0]:end])
	}
	return sections
}

func rankAndExtractDocs(repo string, docRels []string, keywords map[string]bool, maxTokens int) (string, []string) {
	if len(docRels) == 0 || maxTokens <= 0 {
		return "", nil
	}
	type chunk struct {
		score int
		rel   string
		text  string
	}
	var chunks []chunk
	for _, rel := range docRels {
		full := filepath.Join(repo, filepath.FromSlash(rel))
		info, err := os.Stat(full)
		if err != nil || info.Size() > 256000 {
			continue
		}
		raw, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		text := strings.TrimSpace(string(raw))
		if text == "" {
			continue
		}
		lowRel := strings.ToLower(rel)
		pathBonus := 0
		for kw := range keywords {
			if strings.Contains(lowRel, kw) {
				pathBonus += 3
			}
		}
		baseLower := strings.ToLower(filepath.Base(rel))
		for _, sec := range splitMarkdownSections(text) {
			secClean := strings.TrimSpace(sec)
			if len(secClean) < 20 {
				continue
			}
			lowSec := strings.ToLower(secClean)
			hits := 0
			for kw := range keywords {
				if strings.Contains(lowSec, kw) {
					hits++
				}
			}
			score := hits + pathBonus
			if score == 0 && (baseLower == "readme.md" || baseLower == "acceptance.md" || baseLower == "spec.md") {
				score = 1
			}
			if score > 0 {
				chunks = append(chunks, chunk{score: score, rel: rel, text: secClean})
			}
		}
	}
	if len(chunks) == 0 {
		return "", nil
	}
	sort.SliceStable(chunks, func(i, j int) bool { return chunks[i].score > chunks[j].score })

	var blocks []string
	var usedDocs []string
	usedDocSet := map[string]bool{}
	seenChunk := map[string]bool{}
	usedTokens := 0

	for _, c := range chunks {
		prefix := truncateUTF8(c.text, 80)
		sig := c.rel + ":" + prefix
		if seenChunk[sig] {
			continue
		}
		seenChunk[sig] = true
		remaining := maxTokens - usedTokens
		if remaining < 120 {
			break
		}
		block := fmt.Sprintf("### DOC: %s\n%s\n", c.rel, c.text)
		est := estimateTokens(block)
		if est > remaining {
			block = truncateToTokens(block, remaining)
			est = estimateTokens(block)
		}
		blocks = append(blocks, block)
		usedTokens += est
		if !usedDocSet[c.rel] {
			usedDocSet[c.rel] = true
			usedDocs = append(usedDocs, c.rel)
		}
		if len(blocks) >= 8 {
			break
		}
	}
	return strings.TrimSpace(strings.Join(blocks, "\n")), usedDocs
}

// readBaseFile returns the file content at the base revision for the active
// diff mode so Layer 1 can inspect @invariant blocks even when the marker line
// sits outside the 3-line unified diff context.
func readBaseFile(repo, revRange string, stagedOnly bool, relPath string) (string, bool) {
	baseRev := "HEAD"
	if revRange != "" {
		if idx := strings.Index(revRange, "..."); idx >= 0 {
			left := strings.TrimSpace(revRange[:idx])
			right := strings.TrimSpace(revRange[idx+3:])
			if left == "" {
				left = "HEAD"
			}
			if right == "" {
				right = "HEAD"
			}
			rc, out, _ := runGit(repo, "merge-base", left, right)
			if rc == 0 && strings.TrimSpace(out) != "" {
				baseRev = strings.TrimSpace(out)
			} else {
				baseRev = left
			}
		} else if idx := strings.Index(revRange, ".."); idx >= 0 {
			left := strings.TrimSpace(revRange[:idx])
			if left != "" {
				baseRev = left
			}
		} else {
			baseRev = strings.TrimSpace(revRange)
		}
	}
	_ = stagedOnly
	rc, out, _ := runGit(repo, "show", baseRev+":"+filepath.ToSlash(relPath))
	if rc != 0 {
		return "", false
	}
	return out, true
}

func readLimitedLocalFile(path string, maxBytes int64) (string, bool) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() > maxBytes {
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || int64(len(raw)) > maxBytes {
		return "", false
	}
	return string(raw), true
}

func readLimitedGitObject(repo, objSpec string, maxBytes int64) (string, bool) {
	rcSize, sizeOut, _ := runGit(repo, "cat-file", "-s", objSpec)
	if rcSize != 0 {
		return "", false
	}
	if size, err := strconv.ParseInt(strings.TrimSpace(sizeOut), 10, 64); err != nil || size > maxBytes {
		return "", false
	}
	rc, out, _ := runGit(repo, "show", objSpec)
	if rc != 0 || int64(len(out)) > maxBytes {
		return "", false
	}
	return out, true
}

// readTargetFile returns the lines of the new-side (target) file for the active
// diff mode so Layer 1 can initialize multi-line comment and raw-string scan
// state accurately up to each hunk's target line. Oversized files exceeding
// maxTargetFileBytes are gracefully skipped so Layer 1 falls back cleanly.
func readTargetFile(repo, revRange string, stagedOnly bool, relPath string) ([]string, bool) {
	if repo == "" || relPath == "" {
		return nil, false
	}
	var content string
	var ok bool
	if revRange != "" {
		var right string
		if idx := strings.Index(revRange, "..."); idx >= 0 {
			right = strings.TrimSpace(revRange[idx+3:])
			if right == "" {
				right = "HEAD"
			}
		} else if idx := strings.Index(revRange, ".."); idx >= 0 {
			right = strings.TrimSpace(revRange[idx+2:])
			if right == "" {
				right = "HEAD"
			}
		}
		if right != "" {
			content, ok = readLimitedGitObject(repo, right+":"+filepath.ToSlash(relPath), maxTargetFileBytes)
		} else {
			content, ok = readLimitedLocalFile(filepath.Join(repo, filepath.FromSlash(relPath)), maxTargetFileBytes)
		}
	} else if stagedOnly {
		content, ok = readLimitedGitObject(repo, ":"+filepath.ToSlash(relPath), maxTargetFileBytes)
	} else {
		content, ok = readLimitedLocalFile(filepath.Join(repo, filepath.FromSlash(relPath)), maxTargetFileBytes)
	}
	if !ok {
		return nil, false
	}
	return strings.Split(content, "\n"), true
}

func detectLintReminder(repo string, changedFiles []string) string {
	var hasRust, hasGo, hasPy, hasJS, hasC, hasShell, hasOtherCode bool
	for _, f := range changedFiles {
		ext := strings.ToLower(filepath.Ext(f))
		if docExtensions[ext] || ext == ".json" || ext == ".yaml" || ext == ".yml" || ext == ".toml" {
			continue
		}
		switch ext {
		case ".rs":
			hasRust = true
		case ".go":
			hasGo = true
		case ".py":
			hasPy = true
		case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs":
			hasJS = true
		case ".c", ".cc", ".cpp", ".cxx", ".h", ".hpp":
			hasC = true
		case ".sh", ".bash":
			hasShell = true
		default:
			if ext != "" {
				hasOtherCode = true
			}
		}
	}

	var cmds []string
	if hasRust {
		cmds = append(cmds, "cargo clippy --all-targets")
	}
	if hasGo {
		cmds = append(cmds, "golangci-lint run (or go vet ./...)")
	}
	if hasPy {
		cmds = append(cmds, "ruff check .")
	}
	if hasJS {
		if _, err := os.Stat(filepath.Join(repo, "package.json")); err == nil {
			cmds = append(cmds, "npm run lint")
		} else {
			cmds = append(cmds, "eslint .")
		}
	}
	if hasC {
		cmds = append(cmds, "clang-tidy")
	}
	if hasShell {
		cmds = append(cmds, "shellcheck")
	}
	if len(cmds) > 0 {
		return "Run linter on modified code before finalizing: " + strings.Join(cmds, "; ")
	}
	if hasOtherCode {
		return "Run your project's linter on the modified source files before finalizing."
	}
	return ""
}
