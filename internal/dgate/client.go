package dgate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type inputBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type decisionRequest struct {
	Model     string                  `json:"model"`
	Input     []inputBlock            `json:"input"`
	Questions map[string]noulQuestion `json:"questions"`
}

type noulAnswer struct {
	Type       string   `json:"type"`
	Noul       *float64 `json:"noul"`
	Confidence *float64 `json:"confidence"`
}

type usageStats struct {
	TotalInputTokens  int `json:"total_input_tokens"`
	TotalOutputTokens int `json:"total_output_tokens"`
	TotalTokens       int `json:"total_tokens"`
}

type promptFeedback struct {
	BlockReason        string `json:"block_reason"`
	BlockReasonMessage string `json:"block_reason_message"`
}

type decisionResponse struct {
	Answers        map[string]noulAnswer `json:"answers"`
	Usage          usageStats            `json:"usage"`
	PromptFeedback *promptFeedback       `json:"prompt_feedback"`
}

type cacheEntry struct {
	Status string  `json:"status"`
	Reason string  `json:"reason,omitempty"`
	Blocks int     `json:"blocks,omitempty"`
	Asks   int     `json:"asks,omitempty"`
	TS     float64 `json:"ts"`
}

func callDecisionsAPI(endpoint, apiKey string, payload decisionRequest, timeout time.Duration) (decisionResponse, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return decisionResponse{}, fmt.Errorf("marshal request: %w", err)
	}

	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return decisionResponse{}, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", apiKey)
	ua := os.Getenv("DGATE_USER_AGENT")
	if ua == "" {
		ua = "dgate/0.2.0"
	}
	req.Header.Set("User-Agent", ua)

	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return decisionResponse{}, fmt.Errorf("network error: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return decisionResponse{}, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := string(raw)
		if len(snippet) > 400 {
			snippet = snippet[:400]
		}
		return decisionResponse{}, fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
	}

	var parsed decisionResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return decisionResponse{}, fmt.Errorf("decode response: %w", err)
	}
	return parsed, nil
}

func loadCache(cachePath string) map[string]cacheEntry {
	raw, err := os.ReadFile(cachePath)
	if err != nil {
		return map[string]cacheEntry{}
	}
	var cache map[string]cacheEntry
	if err := json.Unmarshal(raw, &cache); err != nil || cache == nil {
		return map[string]cacheEntry{}
	}
	return cache
}

func saveCache(cachePath string, cache map[string]cacheEntry) {
	if len(cache) > 100 {
		type kv struct {
			k  string
			ts float64
		}
		items := make([]kv, 0, len(cache))
		for k, v := range cache {
			items = append(items, kv{k: k, ts: v.TS})
		}
		sort.Slice(items, func(i, j int) bool { return items[i].ts < items[j].ts })
		for _, old := range items[:len(items)-100] {
			delete(cache, old.k)
		}
	}
	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(cachePath), 0o755)
	_ = os.WriteFile(cachePath, data, 0o600)
}

func defaultRulesPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "dgate", "rules.json")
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
