package dgate

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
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

// darwinSystemCertBundle is the PEM root bundle macOS ships at a stable
// path. It is only used as a fallback when the sandbox blocks trustd.
const darwinSystemCertBundle = "/etc/ssl/cert.pem"

// tlsFallbackNotice, when set (verbose mode), receives one line when the
// darwin sandbox fallback engages.
var tlsFallbackNotice func(string)

func loadCertPoolFromPEMFile(path string) (*x509.CertPool, error) {
	pemBytes, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read CA bundle %s: %w", path, err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pemBytes) {
		return nil, fmt.Errorf("CA bundle %s contains no valid PEM certificates", path)
	}
	return pool, nil
}

func httpClientWithRootCAs(pool *x509.CertPool) *http.Client {
	transport := &http.Transport{}
	if dt, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = dt.Clone()
	}
	tlsConfig := &tls.Config{}
	if transport.TLSClientConfig != nil {
		tlsConfig = transport.TLSClientConfig.Clone()
	}
	tlsConfig.RootCAs = pool
	if tlsConfig.MinVersion < tls.VersionTLS12 {
		tlsConfig.MinVersion = tls.VersionTLS12
	}
	transport.TLSClientConfig = tlsConfig
	return &http.Client{Transport: transport}
}

// layer2HTTPClient returns the client for Layer 2 API calls. When
// SSL_CERT_FILE is set, its PEM bundle becomes the explicit RootCAs
// (Go on darwin otherwise ignores SSL_CERT_FILE and asks trustd, which
// sandboxed agents cannot reach). An unreadable or empty bundle is a
// hard error, never a silent downgrade. When unset, the shared client
// keeps default system verification.
func layer2HTTPClient() (*http.Client, error) {
	certFile := os.Getenv("SSL_CERT_FILE")
	if certFile == "" {
		return sharedHTTPClient, nil
	}
	pool, err := loadCertPoolFromPEMFile(certFile)
	if err != nil {
		return nil, fmt.Errorf("SSL_CERT_FILE: %w", err)
	}
	return httpClientWithRootCAs(pool), nil
}

// isDarwinSandboxTrustError reports whether err is exactly the macOS
// sandbox trustd block (OSStatus -26276). Genuine TLS failures such as
// expired certificates, hostname mismatches, or unknown CAs must never
// match, so they are never retried against a different root store.
func isDarwinSandboxTrustError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "OSStatus -26276")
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

	client, err := layer2HTTPClient()
	if err != nil {
		return decisionResponse{}, err
	}

	buildRequest := func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("build request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-goog-api-key", apiKey)
		ua := os.Getenv("DGATE_USER_AGENT")
		if ua == "" {
			ua = "dgate/" + Version
		}
		req.Header.Set("User-Agent", ua)
		return req, nil
	}

	req, err := buildRequest()
	if err != nil {
		return decisionResponse{}, err
	}
	resp, err := client.Do(req)
	if err != nil && os.Getenv("SSL_CERT_FILE") == "" && runtime.GOOS == "darwin" && isDarwinSandboxTrustError(err) {
		// The sandbox blocked trustd, so system verification never ran.
		// Retry once with full verification against the on-disk bundle.
		pool, poolErr := loadCertPoolFromPEMFile(darwinSystemCertBundle)
		if poolErr != nil {
			return decisionResponse{}, fmt.Errorf("network error: %w (sandbox fallback: %v)", err, poolErr)
		}
		if tlsFallbackNotice != nil {
			tlsFallbackNotice("[dgate] system trust store unreachable (sandbox); retrying Layer 2 with roots from " + darwinSystemCertBundle)
		}
		req, err = buildRequest()
		if err != nil {
			return decisionResponse{}, err
		}
		resp, err = httpClientWithRootCAs(pool).Do(req)
	}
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
