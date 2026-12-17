package dgate

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

const maxUserInfoChars = 512

func defaultUserInfoPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "dgate", "userinfo.md")
}

// countNonWhitespaceChars counts Unicode characters excluding whitespace so
// Chinese characters and concise English lines are measured fairly against the 512-char cap.
func countNonWhitespaceChars(text string) int {
	count := 0
	for _, r := range text {
		if !unicode.IsSpace(r) {
			count++
		}
	}
	return count
}

// loadAndValidateUserInfo reads userinfo.md if present and enforces the hard 512-char limit.
// Returns (content, charCount, exists, err).
func loadAndValidateUserInfo(path string) (string, int, bool, error) {
	if strings.TrimSpace(path) == "" {
		return "", 0, false, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if isNotExist(err) {
			return "", 0, false, nil
		}
		return "", 0, false, fmt.Errorf("read userinfo.md: %w", err)
	}
	content := strings.TrimSpace(string(raw))
	if content == "" {
		return "", 0, true, nil
	}
	n := countNonWhitespaceChars(content)
	if n > maxUserInfoChars {
		return "", n, true, fmt.Errorf(
			"userinfo.md exceeds the hard %d-character limit (%d/%d non-whitespace chars); trim it to stay concise",
			maxUserInfoChars, n, maxUserInfoChars,
		)
	}
	return content, n, true, nil
}
