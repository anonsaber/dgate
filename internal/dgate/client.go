package dgate

import (
	"bytes"
	"context"
	"encoding/json"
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
	Status   string  `json:"status"`
	Reason   string  `json:"reason,omitempty"`
	Evidence string  `json:"evidence,omitempty"`
	Blocks   int     `json:"blocks,omitempty"`
	TS       float64 `json:"ts"`
}

const maxAPIResponseBytes int64 = 4 << 20 // 4 MiB

// retrySleep is package-injectable so tests can verify exact backoff
// durations without sleeping in real time.
var retrySleep = time.Sleep

func apiRetryBackoff(retryIndex int, base, max time.Duration) time.Duration {
	if base <= 0 {
		return 0
	}
	if max < base {
		max = base
	}
	d := base
	for i := 0; i < retryIndex && d < max; i++ {
		d *= 2
		if d > max {
			d = max
		}
	}
	return d
}

// callDecisionsAPIWithRetry invokes callDecisionsAPI and retries any Layer 2
// API failure (network/timeout, non-2xx HTTP status, response read/decode
// error, or PromptFeedback.BlockReason) up to maxRetries extra times
// (totalAttempts = 1 + maxRetries) with exponential backoff starting at
// baseBackoff and capped at maxBackoff (when baseBackoff <= 0, retries run
// immediately without sleeping; when maxBackoff < baseBackoff, maxBackoff is
// clamped up to baseBackoff).
func callDecisionsAPIWithRetry(
	endpoint, apiKey string,
	payload decisionRequest,
	timeout time.Duration,
	maxRetries int,
	baseBackoff, maxBackoff time.Duration,
) (decisionResponse, int, error) {
	if maxRetries < 0 {
		maxRetries = 0
	}
	if baseBackoff < 0 {
		baseBackoff = 0
	}
	if maxBackoff < 0 {
		maxBackoff = 0
	}
	totalAttempts := 1 + maxRetries
	var lastResp decisionResponse
	var lastErr error
	for attempt := 0; attempt < totalAttempts; attempt++ {
		if attempt > 0 {
			if wait := apiRetryBackoff(attempt-1, baseBackoff, maxBackoff); wait > 0 {
				retrySleep(wait)
			}
		}
		resp, err := callDecisionsAPI(endpoint, apiKey, payload, timeout)
		if err == nil && (resp.PromptFeedback == nil || resp.PromptFeedback.BlockReason == "") {
			return resp, attempt + 1, nil
		}
		lastResp = resp
		lastErr = err
	}
	return lastResp, totalAttempts, lastErr
}

var sharedHTTPClient = newSharedHTTPClient()

func newSharedHTTPClient() *http.Client {
	if dt, ok := http.DefaultTransport.(*http.Transport); ok {
		return &http.Client{Transport: dt.Clone()}
	}
	return &http.Client{}
}

func callDecisionsAPI(endpoint, apiKey string, payload decisionRequest, timeout time.Duration) (decisionResponse, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return decisionResponse{}, fmt.Errorf("marshal request: %w", err)
	}

	ctx := context.Background()
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return decisionResponse{}, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", apiKey)
	ua := os.Getenv("DGATE_USER_AGENT")
	if ua == "" {
		ua = "dgate/" + Version
	}
	req.Header.Set("User-Agent", ua)

	resp, err := sharedHTTPClient.Do(req)
	if err != nil {
		return decisionResponse{}, fmt.Errorf("network error: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIResponseBytes))
	if err != nil {
		return decisionResponse{}, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := truncateUTF8(string(raw), 400)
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

// saveCache persists the local decision/dismissal cache atomically.
// Cache write failures are intentionally fail-open and silent (always cleaning
// up any temporary file on error) so read-only .git directories or filesystem
// hiccups never break `git push` or corrupt strict hook/JSON stdout/stderr contracts.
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
	dir := filepath.Dir(cachePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".dgate_cache-*.tmp")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Close(); err != nil {
		return
	}
	_ = os.Chmod(tmpPath, 0o600)
	if err := os.Rename(tmpPath, cachePath); err != nil {
		return
	}
	cleanup = false
}
