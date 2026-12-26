package dgate

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const defaultLogMaxBytes int64 = 5 * 1024 * 1024

type auditLayer1Hit struct {
	Rule string `json:"rule"`
	File string `json:"file"`
	Line int    `json:"line"`
}

type auditLayer2Hit struct {
	Rule  string  `json:"rule"`
	Score float64 `json:"score"`
}

// auditEvent records high-value gate metadata as a single JSONL line outside
// any repository. Source code snippets and API keys are never persisted.
type auditEvent struct {
	TS              string           `json:"ts"`
	Repo            string           `json:"repo,omitempty"`
	Event           string           `json:"event"`
	Status          string           `json:"status"`
	DiffHash        string           `json:"diff_hash,omitempty"`
	Mode            string           `json:"mode,omitempty"`
	LatencyMS       int64            `json:"latency_ms,omitempty"`
	InputTokens     int              `json:"input_tokens,omitempty"`
	Layer1Hits      []auditLayer1Hit `json:"layer1_hits,omitempty"`
	Layer2Triggered []auditLayer2Hit `json:"layer2_triggered,omitempty"`
	DismissReason   string           `json:"dismiss_reason,omitempty"`
	Evidence        string           `json:"evidence,omitempty"`
	Error           string           `json:"error,omitempty"`
}

type auditSettings struct {
	enabled  bool
	path     string
	maxBytes int64
}

func defaultLogPath() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); xdg != "" {
		return filepath.Join(expandHomePath(xdg), "dgate", "events.jsonl")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".local", "state", "dgate", "events.jsonl")
}

func parseEnvBool(v string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes":
		return true, true
	case "0", "false", "no":
		return false, true
	default:
		return false, false
	}
}

// resolveAuditSettings resolves global audit log settings with precedence:
// environment variable > global config.toml > built-in default.
func resolveAuditSettings(cfg fileConfig) auditSettings {
	enabled := true
	if cfg.LogEnabled != nil {
		enabled = *cfg.LogEnabled
	}
	if b, ok := parseEnvBool(os.Getenv("DGATE_LOG_ENABLED")); ok {
		enabled = b
	}

	logPath := defaultLogPath()
	if cfg.LogFile != nil && strings.TrimSpace(*cfg.LogFile) != "" {
		logPath = expandHomePath(strings.TrimSpace(*cfg.LogFile))
	}
	if envPath := strings.TrimSpace(os.Getenv("DGATE_LOG_FILE")); envPath != "" {
		logPath = expandHomePath(envPath)
	}

	maxBytes := defaultLogMaxBytes
	if cfg.LogMaxBytes != nil && *cfg.LogMaxBytes > 0 {
		maxBytes = *cfg.LogMaxBytes
	}

	return auditSettings{
		enabled:  enabled,
		path:     logPath,
		maxBytes: maxBytes,
	}
}

func canonicalRepoPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	cleaned := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return filepath.Clean(resolved)
	}
	return cleaned
}

func sanitizeAuditError(msg, apiKey string) string {
	s := strings.TrimSpace(msg)
	if s == "" {
		return ""
	}
	if k := strings.TrimSpace(apiKey); k != "" {
		s = strings.ReplaceAll(s, k, "[REDACTED]")
	}
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 240 {
		s = truncateUTF8(s, 237) + "..."
	}
	return s
}

func toAuditLayer1Hits(findings []localFinding) []auditLayer1Hit {
	if len(findings) == 0 {
		return nil
	}
	out := make([]auditLayer1Hit, 0, len(findings))
	for _, f := range findings {
		out = append(out, auditLayer1Hit{
			Rule: f.Rule,
			File: f.File,
			Line: f.Line,
		})
	}
	return out
}

func toAuditLayer2Hits(findings []ruleFinding) []auditLayer2Hit {
	if len(findings) == 0 {
		return nil
	}
	out := make([]auditLayer2Hit, 0, len(findings))
	for _, f := range findings {
		out = append(out, auditLayer2Hit{
			Rule:  f.Rule,
			Score: f.Noul,
		})
	}
	return out
}

// appendAuditEvent appends a single JSONL record to the global state log.
// It rotates to <log_file>.1 once size reaches maxBytes and silently ignores
// all I/O errors so logging never alters gate exit codes or pollutes stdout.
func appendAuditEvent(s auditSettings, ev auditEvent) {
	if !s.enabled || strings.TrimSpace(s.path) == "" {
		return
	}
	if ev.TS == "" {
		ev.TS = time.Now().UTC().Format(time.RFC3339)
	}
	if ev.Repo != "" {
		ev.Repo = canonicalRepoPath(ev.Repo)
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}
	raw = append(raw, '\n')

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	_ = os.Chmod(dir, 0o700)

	withAuditFileLock(s.path+".lock", func() {
		if s.maxBytes > 0 {
			if info, err := os.Stat(s.path); err == nil && info.Size() >= s.maxBytes {
				rotated := s.path + ".1"
				if err := os.Rename(s.path, rotated); err != nil {
					_ = os.Remove(rotated)
					_ = os.Rename(s.path, rotated)
				}
			}
		}

		f, err := os.OpenFile(s.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		_ = f.Chmod(0o600)
		_, _ = f.Write(raw)
		_ = f.Close()
	})
}

func readAuditFile(path string) ([]auditEvent, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()

	var events []auditEvent
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev auditEvent
		if err := json.Unmarshal([]byte(line), &ev); err == nil && ev.Event != "" {
			events = append(events, ev)
		}
	}
	return events, true
}

func resolveRepoFilterCandidates(repoArg string) []string {
	arg := strings.TrimSpace(repoArg)
	if arg == "" {
		return nil
	}
	arg = expandHomePath(arg)
	if root, _, err := resolveGitRootAndDir(arg); err == nil {
		return canonicalPathCandidates(root)
	}
	if abs, err := filepath.Abs(arg); err == nil {
		return canonicalPathCandidates(abs)
	}
	return canonicalPathCandidates(arg)
}

func repoMatchesCandidates(evRepo string, filterCandidates []string) bool {
	if len(filterCandidates) == 0 {
		return true
	}
	if evRepo == "" {
		return false
	}
	evCandidates := canonicalPathCandidates(evRepo)
	for _, a := range evCandidates {
		for _, b := range filterCandidates {
			if a == b {
				return true
			}
		}
	}
	return false
}

func formatAuditSummaryLine(ev auditEvent) string {
	repoLabel := "-"
	if ev.Repo != "" {
		repoLabel = filepath.Base(ev.Repo)
	}
	parts := []string{ev.TS, repoLabel, ev.Event, ev.Status}
	if ev.LatencyMS > 0 {
		parts = append(parts, fmt.Sprintf("%dms", ev.LatencyMS))
	}
	if len(ev.Layer1Hits) > 0 {
		hits := make([]string, 0, len(ev.Layer1Hits))
		for _, h := range ev.Layer1Hits {
			hits = append(hits, fmt.Sprintf("%s@%s:%d", h.Rule, h.File, h.Line))
		}
		parts = append(parts, "L1=["+strings.Join(hits, ", ")+"]")
	}
	if len(ev.Layer2Triggered) > 0 {
		hits := make([]string, 0, len(ev.Layer2Triggered))
		for _, h := range ev.Layer2Triggered {
			hits = append(hits, fmt.Sprintf("%s=%.2f", h.Rule, h.Score))
		}
		parts = append(parts, "L2=["+strings.Join(hits, ", ")+"]")
	}
	if ev.DismissReason != "" {
		parts = append(parts, fmt.Sprintf("reason=%q", ev.DismissReason))
	}
	if ev.Status == "dismissed" || ev.Status == "rejected" {
		// Make it obvious whether dgate checked the claim itself. An empty
		// evidence field on a dismissal means the reason is an unverified
		// self-claim, which used to be indistinguishable in this listing. A
		// rejected dismissal is shown as such, never as "verified".
		switch {
		case ev.Status == "rejected":
			evKind := ev.Evidence
			if evKind == "" {
				evKind = "documented"
			}
			parts = append(parts, fmt.Sprintf("evidence=%s(rejected)", evKind))
		case ev.Evidence == "documented":
			parts = append(parts, "evidence=documented(verified)")
		case ev.Evidence == "user-requested":
			parts = append(parts, "evidence=user-requested(unverified)")
		case ev.Evidence == "false-positive":
			parts = append(parts, "evidence=false-positive(unverified)")
		default:
			parts = append(parts, "evidence=<none>(unverified)")
		}
	}
	if ev.Error != "" {
		parts = append(parts, fmt.Sprintf("err=%q", ev.Error))
	}
	return strings.Join(parts, "  ")
}

// runLogCommand implements `dgate log` to inspect global audit events.
func runLogCommand(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("dgate log", flag.ContinueOnError)
	fs.SetOutput(stderr)

	limit := fs.Int("limit", 20, "Maximum number of recent events to display")
	dismissedOnly := fs.Bool("dismissed", false, "Show only dismiss / dismissed events")
	repoFilter := fs.String("repo", "", "Filter events by repository path (supports '.' and symlinks)")
	statusFilter := fs.String("status", "", "Filter events by status")
	jsonOut := fs.Bool("json", false, "Emit raw JSON array to stdout")
	configFile := fs.String("config", envOrDefault("DGATE_CONFIG_FILE", defaultConfigPath()), "Path to TOML config file")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 1
	}

	cfg, _, _, cfgErr := loadConfig(expandHomePath(*configFile))
	if cfgErr != nil && !isBootstrapPromptLimitError(cfgErr) {
		fmt.Fprintf(stderr, "[dgate] config error: %v\n", cfgErr)
		return 2
	}
	settings := resolveAuditSettings(cfg)

	if settings.path == "" {
		if *jsonOut {
			writeJSON(stdout, []auditEvent{})
		} else {
			fmt.Fprintln(stdout, "[dgate] no audit log path configured.")
		}
		return 0
	}

	oldEvents, hasOld := readAuditFile(settings.path + ".1")
	curEvents, hasCur := readAuditFile(settings.path)
	if !hasOld && !hasCur {
		if *jsonOut {
			writeJSON(stdout, []auditEvent{})
		} else {
			fmt.Fprintf(stdout, "[dgate] no audit log found at %s\n", settings.path)
		}
		return 0
	}

	all := make([]auditEvent, 0, len(oldEvents)+len(curEvents))
	all = append(all, oldEvents...)
	all = append(all, curEvents...)

	filterCandidates := resolveRepoFilterCandidates(*repoFilter)
	statusTarget := strings.TrimSpace(*statusFilter)

	filtered := make([]auditEvent, 0, len(all))
	for _, ev := range all {
		if *dismissedOnly && ev.Event != "dismiss" && ev.Status != "dismissed" {
			continue
		}
		if !repoMatchesCandidates(ev.Repo, filterCandidates) {
			continue
		}
		if statusTarget != "" && !strings.EqualFold(ev.Status, statusTarget) {
			continue
		}
		filtered = append(filtered, ev)
	}

	if *limit > 0 && len(filtered) > *limit {
		filtered = filtered[len(filtered)-*limit:]
	}

	if *jsonOut {
		writeJSON(stdout, filtered)
		return 0
	}
	if len(filtered) == 0 {
		fmt.Fprintln(stdout, "[dgate] no matching audit events.")
		return 0
	}
	for _, ev := range filtered {
		fmt.Fprintln(stdout, formatAuditSummaryLine(ev))
	}
	return 0
}
