package dgate

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// agyHookInput mirrors the JSON payload Antigravity pipes to a hooks.json
// command on stdin. The hook process CWD is the directory containing
// hooks.json (not the workspace repo); the actual workspace path arrives
// via `cwd` / `workspacePaths`.
type agyHookInput struct {
	HookEventName      string   `json:"hookEventName"`
	CWD                string   `json:"cwd"`
	WorkspacePaths     []string `json:"workspacePaths"`
	TerminationReason  string   `json:"terminationReason"`
	ContinuationActive bool     `json:"continuationActive"`
}

// agySessionStartOutput is the strict protojson payload emitted on stdout
// for SessionStart hooks. A non-zero exit or invalid JSON fails open and
// loses the message, so this hook always exits 0.
type agySessionStartOutput struct {
	InjectSteps []agyInjectStep `json:"injectSteps,omitempty"`
}

type agyInjectStep struct {
	SystemMessage *agySystemMessage `json:"systemMessage,omitempty"`
}

type agySystemMessage struct {
	SystemMessage string `json:"systemMessage"`
}

// agyStopOutput is the strict protojson payload emitted on stdout for Stop
// hooks. `decision: continue` with a reason resumes the agent turn so it can
// act on the gate result instead of finishing silently.
type agyStopOutput struct {
	Decision string `json:"decision,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// runHookCommand dispatches `dgate hook <agent>` subcommands.
func runHookCommand(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "agy" {
		fmt.Fprintln(stderr, "[dgate] usage: dgate hook agy [--config <path>]")
		return 1
	}
	return runHookAgy(args[1:], stdin, stdout, stderr)
}

// runHookAgy implements the Antigravity native hooks.json contract for the
// SessionStart and Stop events. It always exits 0 (any gate failure mode is
// reported through the protojson payload, never through the exit code) so
// Antigravity never drops the message or fails the hook open.
func runHookAgy(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("dgate hook agy", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configFile := fs.String("config", envOrDefault("DGATE_CONFIG_FILE", defaultConfigPath()), "Path to TOML config file")
	if err := fs.Parse(args); err != nil {
		return 1
	}

	// Invalid or empty stdin must fail open: emit `{}` and exit 0.
	raw, err := io.ReadAll(stdin)
	if err != nil {
		return writeAgyJSON(stdout, map[string]any{})
	}
	var input agyHookInput
	if json.Unmarshal(raw, &input) != nil || input.HookEventName == "" {
		return writeAgyJSON(stdout, map[string]any{})
	}

	switch input.HookEventName {
	case "SessionStart":
		return agySessionStart(*configFile, stdout)
	case "Stop":
		return agyStop(*configFile, input, stdout)
	default:
		// Unsupported hook event: fail open.
		return writeAgyJSON(stdout, map[string]any{})
	}
}

// agySessionStart injects the config.toml bootstrap_prompt (if any) as a system
// message by running the same `dgate context` code path.
func agySessionStart(configFile string, stdout io.Writer) int {
	var out, errOut strings.Builder
	rc := runContextWithEvent([]string{"--config", configFile}, "hook_agy_session_start", &out, &errOut)

	message := strings.TrimSpace(out.String())
	if rc != 0 {
		// On failure the reason lands on stderr (e.g. a BLOCKED
		// bootstrap_prompt-limit error); forward it as the message instead.
		message = strings.TrimSpace(errOut.String())
	}
	if message == "" {
		return writeAgyJSON(stdout, map[string]any{})
	}
	return writeAgyJSON(stdout, agySessionStartOutput{
		InjectSteps: []agyInjectStep{{
			SystemMessage: &agySystemMessage{SystemMessage: message},
		}},
	})
}

// agyStop maps the gate result onto a Stop decision. Non-NO_TOOL_CALL
// termination reasons (USER_CANCELED, ERROR, MAX_INVOCATIONS, ...) must
// never be blocked, so they pass through untouched. Both Layer 1 BLOCKED
// findings and Layer 2 VERIFY reminders exit 2 and are mapped to
// decision="continue" with exit 0 so the agent resolves them silently.
func agyStop(configFile string, input agyHookInput, stdout io.Writer) int {
	if reason := strings.TrimSpace(input.TerminationReason); reason != "" && reason != "NO_TOOL_CALL" {
		return writeAgyJSON(stdout, map[string]any{})
	}

	repo := strings.TrimSpace(input.CWD)
	if repo == "" && len(input.WorkspacePaths) > 0 {
		repo = strings.TrimSpace(input.WorkspacePaths[0])
	}
	if repo == "" {
		return writeAgyJSON(stdout, map[string]any{})
	}

	gateArgs := []string{"--repo", repo, "--config", configFile}
	if endpoint := strings.TrimSpace(os.Getenv("DGATE_ENDPOINT")); endpoint != "" {
		gateArgs = append(gateArgs, "--endpoint", endpoint)
	}
	var out, errOut strings.Builder
	rc := runWithEvent(gateArgs, "hook_agy_stop", &out, &errOut)
	if rc == 2 {
		reason := strings.TrimSpace(errOut.String())
		if reason == "" {
			reason = strings.TrimSpace(out.String())
		}
		return writeAgyJSON(stdout, agyStopOutput{Decision: "continue", Reason: reason})
	}
	return writeAgyJSON(stdout, map[string]any{})
}

// writeAgyJSON writes strict protojson (no HTML escaping, no extra
// whitespace) and always exits 0.
func writeAgyJSON(stdout io.Writer, v any) int {
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return 0
}
