package dgate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultModel        = "gemini-decision-2"
	defaultEndpoint     = "https://generativelanguage.googleapis.com/v1beta/decisions"
	defaultThreshold    = 0.75
	defaultAskThreshold = 0.45
	defaultMaxTokens    = 37500
	defaultMaxRetries   = 2
	defaultTimeoutSec   = 15.0
)

type ruleFinding struct {
	Rule       string  `json:"rule"`
	Noul       float64 `json:"noul"`
	Confidence float64 `json:"confidence"`
	Hint       string  `json:"hint"`
}

type ruleScore struct {
	Noul       float64 `json:"noul"`
	Confidence float64 `json:"confidence"`
}

type gateReport struct {
	Status                 string               `json:"status"`
	Reason                 string               `json:"reason,omitempty"`
	Cached                 bool                 `json:"cached,omitempty"`
	Mode                   string               `json:"mode,omitempty"`
	Model                  string               `json:"model,omitempty"`
	Threshold              float64              `json:"threshold,omitempty"`
	AskThreshold           float64              `json:"ask_threshold,omitempty"`
	DiffHash               string               `json:"diff_hash,omitempty"`
	LatencyMS              int64                `json:"latency_ms,omitempty"`
	InputTokens            int                  `json:"input_tokens,omitempty"`
	EstimatedInputTokens   int                  `json:"estimated_input_tokens,omitempty"`
	ChangedFiles           []string             `json:"changed_files,omitempty"`
	DocFilesUsed           []string             `json:"doc_files_used,omitempty"`
	CompanionFilesUsed     []string             `json:"companion_files_used,omitempty"`
	Questions              []string             `json:"questions,omitempty"`
	Scores                 map[string]ruleScore `json:"scores,omitempty"`
	Triggered              []ruleFinding        `json:"triggered,omitempty"`
	Borderline             []ruleFinding        `json:"borderline,omitempty"`
	RecommendedUserOptions []string             `json:"recommended_user_options,omitempty"`
	LintReminder           string               `json:"lint_reminder,omitempty"`
	UserInfoChars          int                  `json:"userinfo_chars,omitempty"`
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func sha256HexPrefix(s string, n int) string {
	sum := sha256.Sum256([]byte(s))
	full := hex.EncodeToString(sum[:])
	if n > len(full) {
		return full
	}
	return full[:n]
}

func writeJSON(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func joinUpTo(items []string, limit int) string {
	if len(items) > limit {
		items = items[:limit]
	}
	return strings.Join(items, ", ")
}

func buildPayload(model, diffText, docContext, companionContext, mode string, maxTokens int, questions map[string]noulQuestion) decisionRequest {
	diffRatio := 0.78
	if mode == "with_docs" {
		diffRatio = 0.62
	}
	diffBudget := int(float64(maxTokens) * diffRatio)
	blocks := []inputBlock{
		{Type: "text", Text: fmt.Sprintf("=== GIT DIFF ===\n%s\n", truncateToTokens(diffText, diffBudget))},
	}
	if docContext != "" {
		blocks = append(blocks, inputBlock{Type: "text", Text: fmt.Sprintf("\n=== REPOSITORY DOCS ===\n%s\n", docContext)})
	}
	if companionContext != "" {
		blocks = append(blocks, inputBlock{Type: "text", Text: fmt.Sprintf("\n=== COMPANION CONTEXT ===\n%s\n", companionContext)})
	}
	return decisionRequest{
		Model:     model,
		Input:     blocks,
		Questions: questions,
	}
}

func runContext(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("dgate context", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configFile := fs.String("config", envOrDefault("DGATE_CONFIG_FILE", defaultConfigPath()), "Path to TOML config file")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 1
	}

	cfg, exists, err := loadConfig(expandHomePath(*configFile))
	if err != nil {
		if isUserInfoLimitError(err) {
			fmt.Fprintf(stderr, "[dgate] BLOCKED: %v\n", err)
		} else {
			fmt.Fprintf(stderr, "[dgate] config error: %v\n", err)
		}
		return 2
	}
	if !exists || cfg.UserInfo == "" {
		return 0
	}
	count := countNonWhitespaceChars(cfg.UserInfo)
	fmt.Fprintf(stdout, "[dgate userinfo (%d/%d chars)]\n%s\n", count, maxUserInfoChars, cfg.UserInfo)
	return 0
}

// RunWithStdin is Run plus an explicit stdin reader (used by the Antigravity
// `hook agy` subcommand). Passing nil falls back to os.Stdin.
func RunWithStdin(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "hook" {
		return runHookCommand(args[1:], stdin, stdout, stderr)
	}
	return Run(args, stdout, stderr)
}

func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "hook" {
		return runHookCommand(args[1:], os.Stdin, stdout, stderr)
	}
	if len(args) > 0 && args[0] == "context" {
		return runContext(args[1:], stdout, stderr)
	}
	fs := flag.NewFlagSet("dgate", flag.ContinueOnError)
	fs.SetOutput(stderr)

	repoArg := fs.String("repo", ".", "Target git repository path")
	revRange := fs.String("range", "", "Git diff range (e.g., main..HEAD)")
	staged := fs.Bool("staged", false, "Inspect staged changes only")
	allowHash := fs.String("allow", "", "Record a one-time user-approved exception for a diff hash (or 'current') and exit 0")
	configFile := fs.String("config", envOrDefault("DGATE_CONFIG_FILE", defaultConfigPath()), "Path to TOML config file (default: ~/.config/dgate/config.toml)")
	fs.String("model", defaultModel, "Decision model name")
	fs.String("endpoint", defaultEndpoint, "Decisions API endpoint URL")
	fs.Float64("threshold", defaultThreshold, "High-confidence block threshold in [0, 1]")
	fs.Float64("ask-threshold", defaultAskThreshold, "Borderline ask-user threshold in [0, 1]")
	fs.Int("max-tokens", defaultMaxTokens, "Estimated input token budget")
	fs.Int("max-retries", defaultMaxRetries, "Max consecutive blocks on identical diff before anti-loop pass")
	fs.Float64("timeout", defaultTimeoutSec, "HTTP timeout in seconds")
	dryRun := fs.Bool("dry-run", false, "Build context and print payload summary without calling API")
	force := fs.Bool("force", false, "Bypass .git/.dgate_cache.json")
	skip := fs.Bool("skip", false, "Skip check and exit 0")
	strictAPI := fs.Bool("strict-api", false, "Exit 1 on missing API key or API failure instead of fail-open")
	jsonOut := fs.Bool("json", false, "Emit structured JSON report to stdout")
	verbose := fs.Bool("verbose", false, "Print full rule scores even when passing")
	fs.Bool("lint-reminder", true, "Emit project-specific linter reminder when source code changed")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 1
	}

	skipEnv := strings.ToLower(strings.TrimSpace(os.Getenv("DGATE_SKIP")))
	if *skip || skipEnv == "1" || skipEnv == "true" || skipEnv == "yes" {
		return 0
	}

	// Load config.toml (missing file is fine; errors are fatal).
	cfg, _, cfgErr := loadConfig(expandHomePath(*configFile))
	if cfgErr != nil {
		if isUserInfoLimitError(cfgErr) {
			fmt.Fprintf(stderr, "[dgate] BLOCKED: %v\n", cfgErr)
		} else {
			fmt.Fprintf(stderr, "[dgate] config error: %v\n", cfgErr)
		}
		return 2
	}

	// Layer precedence: built-in default -> config.toml -> env var -> CLI flag.
	// Explicit zero values in config.toml (e.g. lint_reminder = false,
	// max_retries = 0) must win over env vars, so the pointer fields stay
	// distinguishable from unset keys.
	cliSet := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { cliSet[f.Name] = true })

	resolveString := func(name, envKey string, cfgVal *string) string {
		val := fs.Lookup(name).DefValue // built-in default
		if cfgVal != nil && *cfgVal != "" {
			val = *cfgVal
		}
		if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
			val = v
		}
		if cliSet[name] {
			val = fs.Lookup(name).Value.String()
		}
		return val
	}

	resolveFloat := func(name, envKey string, cfgVal *float64, fallback float64) float64 {
		val := fallback
		if cfgVal != nil {
			val = *cfgVal
		}
		if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				val = f
			}
		}
		if cliSet[name] {
			if f, err := strconv.ParseFloat(fs.Lookup(name).Value.String(), 64); err == nil {
				val = f
			}
		}
		return val
	}

	resolveInt := func(name, envKey string, cfgVal *int, fallback int) int {
		val := fallback
		if cfgVal != nil {
			val = *cfgVal
		}
		if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				val = n
			}
		}
		if cliSet[name] {
			if n, err := strconv.Atoi(fs.Lookup(name).Value.String()); err == nil {
				val = n
			}
		}
		return val
	}

	resolveBool := func(name string, envKey string, cfgVal *bool, fallback bool) bool {
		val := fallback
		if cfgVal != nil {
			val = *cfgVal
		}
		if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
			val = v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
		}
		if cliSet[name] {
			if b, err := strconv.ParseBool(fs.Lookup(name).Value.String()); err == nil {
				val = b
			}
		}
		return val
	}

	modelName := resolveString("model", "DGATE_MODEL", cfg.Model)
	endpointURL := resolveString("endpoint", "DGATE_ENDPOINT", cfg.Endpoint)
	thresholdVal := resolveFloat("threshold", "DGATE_THRESHOLD", cfg.Threshold, defaultThreshold)
	askThresholdVal := resolveFloat("ask-threshold", "DGATE_ASK_THRESHOLD", cfg.AskThreshold, defaultAskThreshold)
	maxTokensVal := resolveInt("max-tokens", "DGATE_MAX_TOKENS", cfg.MaxTokens, defaultMaxTokens)
	maxRetriesVal := resolveInt("max-retries", "DGATE_MAX_RETRIES", cfg.MaxRetries, defaultMaxRetries)
	timeoutVal := resolveFloat("timeout", "DGATE_TIMEOUT", cfg.Timeout, defaultTimeoutSec)
	lintReminderEnabled := resolveBool("lint-reminder", "DGATE_LINT_REMINDER", cfg.LintReminder, true)

	userInfoContent := cfg.UserInfo
	userInfoCount := 0
	if userInfoContent != "" {
		userInfoCount = countNonWhitespaceChars(userInfoContent)
	}

	repoRoot, gitDir, err := resolveGitRootAndDir(*repoArg)
	if err != nil {
		if *strictAPI {
			fmt.Fprintf(stderr, "[dgate] error: %v\n", err)
			return 1
		}
		return 0
	}

	cachePath := filepath.Join(gitDir, ".dgate_cache.json")

	if strings.TrimSpace(*allowHash) != "" {
		target := strings.TrimSpace(*allowHash)
		if target == "current" {
			diffText, _, err := collectDiff(repoRoot, *revRange, *staged)
			if err != nil {
				fmt.Fprintf(stderr, "[dgate] error: %v\n", err)
				return 1
			}
			if diffText == "" {
				fmt.Fprintln(stdout, "[dgate] nothing to allow: working diff is empty.")
				return 0
			}
			target = sha256HexPrefix(diffText, 16)
		}
		cache := loadCache(cachePath)
		cache["approved:"+target] = cacheEntry{
			Status: "pass",
			Reason: "user_approved",
			TS:     float64(time.Now().Unix()),
		}
		saveCache(cachePath, cache)
		if *jsonOut {
			writeJSON(stdout, map[string]string{"status": "approved", "diff_hash": target})
		} else {
			fmt.Fprintf(stdout, "[dgate] approved exception for diff %s.\n", target)
		}
		return 0
	}

	diffText, changedFiles, err := collectDiff(repoRoot, *revRange, *staged)
	if err != nil {
		if *strictAPI {
			fmt.Fprintf(stderr, "[dgate] error: %v\n", err)
			return 1
		}
		return 0
	}

	if diffText == "" {
		if *jsonOut {
			writeJSON(stdout, gateReport{Status: "pass", Reason: "empty_diff"})
		} else if *verbose || *dryRun {
			fmt.Fprintln(stdout, "[dgate] pass: no changes to verify.")
		}
		return 0
	}

	keywords := extractKeywords(changedFiles, diffText)
	docFiles := discoverDocFiles(repoRoot)
	docBudget := int(float64(maxTokensVal) * 0.25)
	docContext, usedDocs := rankAndExtractDocs(repoRoot, docFiles, keywords, docBudget)
	mode := "no_docs"
	if docContext != "" {
		mode = "with_docs"
	}

	compRatio := 0.22
	if mode == "with_docs" {
		compRatio = 0.13
	}
	compBudget := int(float64(maxTokensVal) * compRatio)
	companionContext, usedCompanions := sniffCompanionContext(repoRoot, changedFiles, keywords, compBudget)

	userRules := cfg.Rules
	questions, hints := buildQuestions(mode, userRules)
	payload := buildPayload(modelName, diffText, docContext, companionContext, mode, maxTokensVal, questions)

	estTokens := 0
	for _, b := range payload.Input {
		estTokens += estimateTokens(b.Text)
	}

	qNames := make([]string, 0, len(questions))
	for k := range questions {
		qNames = append(qNames, k)
	}
	sort.Strings(qNames)

	if *dryRun {
		writeJSON(stdout, gateReport{
			Status:               "dry_run",
			Mode:                 mode,
			Model:                modelName,
			Threshold:            thresholdVal,
			AskThreshold:         askThresholdVal,
			EstimatedInputTokens: estTokens,
			ChangedFiles:         changedFiles,
			DocFilesUsed:         usedDocs,
			CompanionFilesUsed:   usedCompanions,
			Questions:            qNames,
		})
		return 0
	}

	diffHash := sha256HexPrefix(diffText, 16)
	qBytes, _ := json.Marshal(questions)
	rulesSig := sha256HexPrefix(string(qBytes), 12)
	cacheKey := sha256HexPrefix(
		fmt.Sprintf("%s:%s:%s:%.3f:%.3f:%s:%s", diffHash, mode, modelName, thresholdVal, askThresholdVal, rulesVersion, rulesSig),
		24,
	)
	cache := loadCache(cachePath)

	if !*force {
		if _, ok := cache["approved:"+diffHash]; ok {
			if *jsonOut {
				writeJSON(stdout, gateReport{Status: "pass", Reason: "user_approved", DiffHash: diffHash})
			} else if *verbose {
				fmt.Fprintf(stdout, "[dgate] pass (user_approved, diff=%s)\n", diffHash)
			}
			return 0
		}
		if entry, ok := cache[cacheKey]; ok {
			if entry.Status == "pass" {
				if *jsonOut {
					writeJSON(stdout, gateReport{Status: "pass", Cached: true, Mode: mode, DiffHash: diffHash})
				} else if *verbose {
					fmt.Fprintf(stdout, "[dgate] pass (cached, mode=%s, diff=%s)\n", mode, diffHash)
				}
				return 0
			}
			if entry.Status == "ask_user" && entry.Asks >= 1 {
				if *jsonOut {
					writeJSON(stdout, gateReport{Status: "pass", Reason: "anti_nag_bypass", DiffHash: diffHash})
				} else {
					fmt.Fprintf(stderr, "[dgate] anti-nag bypass: already asked user about diff %s; allowing pass.\n", diffHash)
				}
				return 0
			}
			if entry.Blocks >= maxRetriesVal {
				if *jsonOut {
					writeJSON(stdout, gateReport{Status: "pass", Reason: "anti_loop_bypass", DiffHash: diffHash})
				} else {
					fmt.Fprintf(stderr, "[dgate] anti-loop bypass: diff %s already blocked %d/%d times; allowing pass.\n", diffHash, entry.Blocks, maxRetriesVal)
				}
				return 0
			}
		}
	}

	// Resolve the API key: GEMINI_API_KEY env var > config.toml api_key >
	// empty. An empty key still fails open (exit 0) unless --strict-api.
	apiKey := strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
	if apiKey == "" && cfg.APIKey != nil {
		apiKey = strings.TrimSpace(*cfg.APIKey)
	}
	if apiKey == "" {
		fmt.Fprintln(stderr, "[dgate] skipped: GEMINI_API_KEY is not set (use --strict-api to fail closed).")
		if *strictAPI {
			return 1
		}
		return 0
	}

	start := time.Now()
	resp, err := callDecisionsAPI(endpointURL, apiKey, payload, time.Duration(timeoutVal*float64(time.Second)))
	if err != nil {
		fmt.Fprintf(stderr, "[dgate] api error: %v\n", err)
		if *strictAPI {
			return 1
		}
		return 0
	}
	elapsedMS := time.Since(start).Milliseconds()

	if resp.PromptFeedback != nil && resp.PromptFeedback.BlockReason != "" {
		fmt.Fprintf(stderr, "[dgate] skipped: input blocked by API policy (%s).\n", resp.PromptFeedback.BlockReason)
		if *strictAPI {
			return 1
		}
		return 0
	}

	scores := make(map[string]ruleScore, len(qNames))
	var blocked []ruleFinding
	var borderline []ruleFinding

	for _, qid := range qNames {
		ans, ok := resp.Answers[qid]
		if !ok || ans.Noul == nil {
			continue
		}
		prob := *ans.Noul
		conf := prob
		if 1.0-prob > conf {
			conf = 1.0 - prob
		}
		if ans.Confidence != nil {
			conf = *ans.Confidence
		}
		scores[qid] = ruleScore{Noul: prob, Confidence: conf}
		finding := ruleFinding{Rule: qid, Noul: prob, Confidence: conf, Hint: hints[qid]}
		if prob >= thresholdVal {
			blocked = append(blocked, finding)
		} else if askThresholdVal < thresholdVal && prob >= askThresholdVal {
			borderline = append(borderline, finding)
		}
	}

	sort.Slice(blocked, func(i, j int) bool { return blocked[i].Noul > blocked[j].Noul })
	sort.Slice(borderline, func(i, j int) bool { return borderline[i].Noul > borderline[j].Noul })

	inputTokens := resp.Usage.TotalInputTokens
	if inputTokens == 0 {
		inputTokens = estTokens
	}

	status := "pass"
	if len(blocked) > 0 {
		status = "block"
	} else if len(borderline) > 0 {
		status = "ask_user"
	}

	var recOpts []string
	if status == "ask_user" {
		recOpts = []string{
			"Fix the flagged borderline issue(s) now",
			fmt.Sprintf("Allow this exception once (run: dgate --allow %s)", diffHash),
			"Disable or adjust the rule globally in ~/.config/dgate/config.toml",
		}
	}

	lintReminderText := ""
	if lintReminderEnabled {
		lintReminderText = detectLintReminder(repoRoot, changedFiles)
	}

	report := gateReport{
		Status:                 status,
		Mode:                   mode,
		Model:                  modelName,
		Threshold:              thresholdVal,
		AskThreshold:           askThresholdVal,
		DiffHash:               diffHash,
		LatencyMS:              elapsedMS,
		InputTokens:            inputTokens,
		ChangedFiles:           changedFiles,
		DocFilesUsed:           usedDocs,
		CompanionFilesUsed:     usedCompanions,
		Scores:                 scores,
		Triggered:              blocked,
		Borderline:             borderline,
		RecommendedUserOptions: recOpts,
		LintReminder:           lintReminderText,
		UserInfoChars:          userInfoCount,
	}

	switch status {
	case "block":
		newBlocks := cache[cacheKey].Blocks + 1
		cache[cacheKey] = cacheEntry{Status: "block", Blocks: newBlocks, TS: float64(time.Now().Unix())}
		saveCache(cachePath, cache)

		if *jsonOut {
			writeJSON(stdout, report)
		} else {
			fmt.Fprintf(
				stderr,
				"[dgate] BLOCKED (%d rule(s) >= %.2f | mode=%s | %d tok | %d ms | attempt %d/%d)\n",
				len(blocked), thresholdVal, mode, inputTokens, elapsedMS, newBlocks, maxRetriesVal,
			)
			for _, f := range blocked {
				fmt.Fprintf(stderr, "  - %s: P(risk)=%.3f (conf=%.2f) -> %s\n", f.Rule, f.Noul, f.Confidence, f.Hint)
			}
			fmt.Fprintf(stderr, "  diff files: %s\n", joinUpTo(changedFiles, 8))
			if len(usedDocs) > 0 {
				fmt.Fprintf(stderr, "  docs checked: %s\n", joinUpTo(usedDocs, 6))
			}
			if len(usedCompanions) > 0 {
				fmt.Fprintf(stderr, "  companions checked: %s\n", joinUpTo(usedCompanions, 6))
			}
			if lintReminderText != "" {
				fmt.Fprintf(stderr, "  lint reminder: %s\n", lintReminderText)
			}
			fmt.Fprintf(stderr, "  Review and fix the triggered high-confidence issues above (or run 'dgate --allow %s' if explicitly approved).\n", diffHash)
		}
		return 2

	case "ask_user":
		newAsks := cache[cacheKey].Asks + 1
		cache[cacheKey] = cacheEntry{Status: "ask_user", Asks: newAsks, TS: float64(time.Now().Unix())}
		saveCache(cachePath, cache)

		if *jsonOut {
			writeJSON(stdout, report)
		} else {
			fmt.Fprintf(
				stderr,
				"[dgate] NEEDS_USER_DECISION (%d borderline rule(s) in [%.2f, %.2f) | mode=%s | %d tok | %d ms | diff=%s)\n",
				len(borderline), askThresholdVal, thresholdVal, mode, inputTokens, elapsedMS, diffHash,
			)
			for _, f := range borderline {
				fmt.Fprintf(stderr, "  - %s: P(risk)=%.3f (conf=%.2f) -> %s\n", f.Rule, f.Noul, f.Confidence, f.Hint)
			}
			fmt.Fprintf(stderr, "  diff files: %s\n", joinUpTo(changedFiles, 8))
			fmt.Fprintln(stderr, "  AGENT ACTION: Do NOT blindly rewrite code yet. Present an interactive choice to the user with these options:")
			fmt.Fprintln(stderr, "    1) Fix the flagged borderline issue(s)")
			fmt.Fprintf(stderr, "    2) Allow this exception once (run `dgate --allow %s`)\n", diffHash)
			fmt.Fprintln(stderr, "    3) Adjust or disable the rule in ~/.config/dgate/config.toml")
			if userInfoContent != "" {
				fmt.Fprintln(stderr, "  USER COMMUNICATION PREFERENCES (follow when presenting options):")
				for _, ln := range strings.Split(userInfoContent, "\n") {
					if strings.TrimSpace(ln) != "" {
						fmt.Fprintf(stderr, "    %s\n", ln)
					}
				}
			}
			if lintReminderText != "" {
				fmt.Fprintf(stderr, "  lint reminder: %s\n", lintReminderText)
			}
		}
		return 2

	default:
		cache[cacheKey] = cacheEntry{Status: "pass", Blocks: 0, TS: float64(time.Now().Unix())}
		saveCache(cachePath, cache)

		if *jsonOut {
			writeJSON(stdout, report)
		} else {
			if *verbose {
				parts := make([]string, 0, len(qNames))
				for _, k := range qNames {
					if s, ok := scores[k]; ok {
						parts = append(parts, fmt.Sprintf("%s=%.3f", k, s.Noul))
					}
				}
				fmt.Fprintf(stdout, "[dgate] pass (mode=%s | %d tok | %d ms | %s)\n", mode, inputTokens, elapsedMS, strings.Join(parts, ", "))
			}
			if lintReminderText != "" {
				fmt.Fprintf(stdout, "[dgate] lint reminder: %s\n", lintReminderText)
			}
		}
		return 0
	}
}
