package dgate

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
)

// forceCount counts repeated --force flags. Deleting an existing config
// requires writing --force twice, so a single stray flag (or shell history
// recall) can never wipe a hand-tuned rules file.
type forceCount int

func (f *forceCount) String() string { return strconv.Itoa(int(*f)) }

func (f *forceCount) Set(string) error {
	*f++
	return nil
}

func (f *forceCount) IsBoolFlag() bool { return true }

// defaultConfigTOML is the seed written by `dgate reconfigure`. It mirrors
// install.sh's ensure_config_file so both paths produce the same file.
func defaultConfigTOML(envFilePath string) string {
	return fmt.Sprintf(`# dgate rules file (~/.config/dgate/config.toml)
# All options: https://github.com/anonsaber/dgate/blob/main/examples/config.example.toml
# The Layer 2 API key does NOT belong here; put it in %s as
#   %s=<your-google-ai-studio-key>
# Disable any rule below (or a built-in rule) with `+"`enabled = false`"+`.

bootstrap_prompt = """
Vibe-coding first: plain language, zero flattery—push back on flaws directly. Lead with impact, options (pros/cons), and your pick; keep code details in code unless asked.
Read relevant code first. For non-trivial choices, debate alternatives and failure modes (self-debate or peer agents when available) and share a brief plan before coding.
Keep solutions minimal and build with building blocks: reuse existing code, stdlib, or popular maintained libraries over large custom builds. Never hand-roll common infrastructure (JSON/TOML/YAML parsing, cryptography, SemVer, HTTP, CLI parsing) where a well-known library exists; if hand-rolling is truly required, state the constraint and mark it with @invariant. Never cut validation, error handling, security, or dedicated tests.
Mark deliberate workarounds with @invariant + repo docs. End with unchecked risks.
"""

[rules.unnecessary_over_engineering]
mode = "all"
instructions = "Does the GIT DIFF introduce obvious over-engineering or reinvent the wheel where existing helpers, stdlib/native features, or a popular maintained open-source library should be used?"
true_description = "Adds single-use abstractions, unused layers/hooks, or hand-rolled common infrastructure (JSON/TOML/YAML parsing or serialization, hashing/HMAC/PBKDF2/Base64 or other cryptography, SemVer parsing, HTTP protocol handling, CLI argument parsing, UUID generation) where existing helpers, stdlib/native features, or a popular maintained library should be used, without an @invariant in the diff documenting a concrete constraint that forbids the library."
false_description = "Minimal direct code, necessary validation, error handling, security, dedicated tests, needed modularity, use of existing helpers/stdlib/popular maintained libraries, or hand-rolled code whose diff carries an @invariant documenting a concrete constraint (for example supply-chain audit, offline build, or single-file distribution) that forbids using a library."
hint = "Build with building blocks: replace hand-rolled common infrastructure with existing helpers, stdlib/native features, or a popular maintained library, or document the forbidding constraint with @invariant (never cut validation, error handling, or security)."

# Optional: uncomment to guard against brittle mocks replacing real E2E tests.
#[rules.prefer_real_e2e_over_mocks]
#mode = "all"
#instructions = "Does the GIT DIFF replace or bypass real end-to-end verification with brittle mocks or stubs?"
#true_description = "Tests mock out core integration paths instead of exercising real end-to-end behavior."
#false_description = "Tests exercise real end-to-end flows or only mock unavoidable external network boundaries."
#hint = "Prefer real end-to-end verification over brittle mocks for core integration paths."
`, envFilePath, apiKeyEnvVar)
}

// runReconfigureCommand (re)creates the default config.toml, the same seed
// install.sh writes on first install. An existing file is only deleted and
// rewritten when --force is given twice; the .env API key file is never
// touched.
func runReconfigureCommand(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("dgate reconfigure", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configFile := fs.String("config", envOrDefault("DGATE_CONFIG_FILE", defaultConfigPath()), "Global TOML settings file to (re)create")
	var force forceCount
	fs.Var(&force, "force", "Delete the existing config and rewrite defaults; must be given twice (--force --force)")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage: dgate reconfigure [--config path] [--force --force]\n\n")
		fmt.Fprintf(stderr, "Create the default config.toml. If one already exists, it is only\ndeleted and rewritten when --force is given twice. The .env API key\nfile next to it is never touched.\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 1
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "[dgate] reconfigure: unexpected arguments: %v\n", fs.Args())
		return 1
	}

	path := expandHomePath(*configFile)
	if path == "" {
		fmt.Fprintf(stderr, "[dgate] reconfigure: no config path (set --config or DGATE_CONFIG_FILE)\n")
		return 1
	}
	if _, err := os.Stat(path); err == nil {
		if force < 2 {
			fmt.Fprintf(stderr, "[dgate] reconfigure: %s already exists; refusing to overwrite. To delete it and rewrite defaults, run: dgate reconfigure --force --force\n", path)
			return 1
		}
		if err := os.Remove(path); err != nil {
			fmt.Fprintf(stderr, "[dgate] reconfigure: delete existing config: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "[dgate] deleted existing config: %s\n", path)
	} else if !os.IsNotExist(err) {
		fmt.Fprintf(stderr, "[dgate] reconfigure: stat config: %v\n", err)
		return 1
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fmt.Fprintf(stderr, "[dgate] reconfigure: create config dir: %v\n", err)
		return 1
	}
	if err := os.WriteFile(path, []byte(defaultConfigTOML(resolveEnvFilePath(path))), 0o600); err != nil {
		fmt.Fprintf(stderr, "[dgate] reconfigure: write config: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "[dgate] created default config: %s\n", path)
	return 0
}
