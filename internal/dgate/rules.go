package dgate

import (
	"encoding/json"
	"os"
	"strings"
)

const rulesVersion = "v4"

type noulCriteria struct {
	TrueDescription  string `json:"true_description"`
	FalseDescription string `json:"false_description"`
}

type noulQuestion struct {
	Type         string        `json:"type"`
	Instructions string        `json:"instructions"`
	Criteria     *noulCriteria `json:"criteria,omitempty"`
}

type userRuleSpec struct {
	Enabled          *bool  `json:"enabled"`
	Mode             string `json:"mode"`
	Instructions     string `json:"instructions"`
	TrueDescription  string `json:"true_description"`
	FalseDescription string `json:"false_description"`
	Hint             string `json:"hint"`
}

var defaultRuleHints = map[string]string{
	"contract_or_api_break":                "Verify public signatures, schemas, protocol constants, and callers remain consistent.",
	"companion_test_or_script_drift":       "Update companion tests, probes, or helper scripts to match the changed behavior.",
	"high_severity_logic_or_safety_bug":    "Fix the logic defect, bounds/null handling error, resource leak, or security flaw in the diff.",
	"inline_or_low_value_tests":            "Prefer meaningful E2E tests; move necessary unit tests into dedicated separate test files instead of inline source blocks.",
	"non_english_code_or_comments":         "Write all source code identifiers, comments, and docstrings in English.",
	"undocumented_workaround_or_deviation": "Document intentional non-best-practice workarounds with both an explicit English rationale comment in code and a matching entry in repository docs.",
	"doc_or_spec_contradiction":            "Align the implementation with the explicit requirements or constants in the repository docs.",
	"doc_drift_needs_update":               "Update the corresponding repository documentation for changed behavior, flags, or architecture.",
}

func loadUserRules(rulesPath string) map[string]userRuleSpec {
	if rulesPath == "" {
		return nil
	}
	raw, err := os.ReadFile(rulesPath)
	if err != nil {
		return nil
	}
	var parsed map[string]userRuleSpec
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil
	}
	return parsed
}

func buildQuestions(mode string, userRules map[string]userRuleSpec) (map[string]noulQuestion, map[string]string) {
	hints := make(map[string]string, len(defaultRuleHints))
	for k, v := range defaultRuleHints {
		hints[k] = v
	}

	questions := map[string]noulQuestion{
		"contract_or_api_break": {
			Type: "noul",
			Instructions: "Does the GIT DIFF break an existing public API, function signature, " +
				"data schema, or wire/protocol contract while leaving callers or " +
				"dependent code inconsistent?",
			Criteria: &noulCriteria{
				TrueDescription: "A concrete breaking change to a signature, schema, constant, or " +
					"contract where callers/consumers are left incompatible.",
				FalseDescription: "Backward-compatible change, internal refactor, or all affected " +
					"callers/consumers are updated consistently.",
			},
		},
		"companion_test_or_script_drift": {
			Type: "noul",
			Instructions: "Does the GIT DIFF change behavior, constants, CLI flags, or outputs " +
				"while leaving companion tests, probes, or helper scripts out of sync " +
				"or asserting outdated behavior?",
			Criteria: &noulCriteria{
				TrueDescription: "Companion tests, probes, or scripts in the provided context now " +
					"contradict the new code behavior or will fail due to stale expectations.",
				FalseDescription: "Tests/scripts are updated in sync, or the diff does not invalidate " +
					"companion tests or scripts.",
			},
		},
		"high_severity_logic_or_safety_bug": {
			Type: "noul",
			Instructions: "Does the GIT DIFF introduce a clear, high-severity logic bug, " +
				"crash/null/bounds failure, resource leak, or security vulnerability " +
				"(such as hardcoded secrets, injection, or broken auth checks)?",
			Criteria: &noulCriteria{
				TrueDescription: "An objectively defective bug or concrete security flaw directly " +
					"visible in the changed lines.",
				FalseDescription: "Code style nits, minor refactoring preferences, speculative edge cases, " +
					"or an intentional workaround explicitly justified in both an inline " +
					"rationale comment and repository documentation.",
			},
		},
		"inline_or_low_value_tests": {
			Type: "noul",
			Instructions: "Does the GIT DIFF add inline unit test blocks inside production source " +
				"files (instead of putting tests in separate test files) OR add " +
				"low-value, tautological, or mock-heavy unit tests where meaningful " +
				"E2E tests or genuinely necessary separated tests should be used?",
			Criteria: &noulCriteria{
				TrueDescription: "The diff embeds new inline unit test blocks (e.g., #[cfg(test)] " +
					"mod tests or in-file test blocks) directly inside production code " +
					"files, or adds trivial/tautological unit tests with little real value.",
				FalseDescription: "No new tests are added, OR added tests live in dedicated separate " +
					"test files and verify real E2E flows or genuinely necessary core logic.",
			},
		},
		"non_english_code_or_comments": {
			Type: "noul",
			Instructions: "Does the GIT DIFF introduce non-English source code identifiers, " +
				"comments, or docstrings inside code files?",
			Criteria: &noulCriteria{
				TrueDescription: "Added or modified code files contain comments, docstrings, or " +
					"identifiers written in a non-English language.",
				FalseDescription: "All code identifiers, comments, and docstrings in source files are " +
					"written in English (localized user-facing docs or i18n text assets are fine).",
			},
		},
		"undocumented_workaround_or_deviation": {
			Type: "noul",
			Instructions: "Does the GIT DIFF introduce a deliberate workaround, weakened safeguard, " +
				"or intentional deviation from standard best practices without BOTH an " +
				"explicit English rationale comment in the code AND a corresponding " +
				"documentation record explaining why the deviation is necessary?",
			Criteria: &noulCriteria{
				TrueDescription: "The diff uses a non-standard workaround, relaxed check, or deliberate " +
					"deviation from best practices while missing an explicit inline rationale " +
					"comment explaining why, or missing a corresponding repository doc entry.",
				FalseDescription: "Standard best-practice code, OR an intentional deviation that is clearly " +
					"justified by both an explicit English rationale comment in code and a " +
					"matching explanation in repository docs.",
			},
		},
	}

	if mode == "with_docs" {
		questions["doc_or_spec_contradiction"] = noulQuestion{
			Type: "noul",
			Instructions: "Does the code in GIT DIFF directly contradict an explicit requirement, " +
				"constant, protocol rule, or invariant stated in the REPOSITORY DOCS section?",
			Criteria: &noulCriteria{
				TrueDescription: "The changed code clearly violates a specific rule, constant, format, " +
					"or invariant explicitly written in the provided repository docs.",
				FalseDescription: "The code aligns with the provided docs, or the docs do not specify " +
					"a conflicting constraint for this change.",
			},
		}
		questions["doc_drift_needs_update"] = noulQuestion{
			Type: "noul",
			Instructions: "Does the GIT DIFF intentionally change documented user-facing behavior, " +
				"CLI flags, configuration, or architecture without updating the " +
				"corresponding REPOSITORY DOCS?",
			Criteria: &noulCriteria{
				TrueDescription: "A documented flag, behavior, schema, or architecture changed in code " +
					"while the matching documentation was left outdated.",
				FalseDescription: "The docs were updated in the diff, or the change is internal and " +
					"does not make the provided docs inaccurate.",
			},
		}
	}

	for qid, spec := range userRules {
		if spec.Enabled != nil && !*spec.Enabled {
			delete(questions, qid)
			continue
		}
		ruleMode := spec.Mode
		if ruleMode == "" {
			ruleMode = "all"
		}
		if ruleMode != "all" && ruleMode != mode {
			continue
		}
		instr := strings.TrimSpace(spec.Instructions)
		if instr == "" {
			continue
		}
		q := noulQuestion{
			Type:         "noul",
			Instructions: instr,
		}
		if spec.TrueDescription != "" || spec.FalseDescription != "" {
			q.Criteria = &noulCriteria{
				TrueDescription:  spec.TrueDescription,
				FalseDescription: spec.FalseDescription,
			}
		}
		questions[qid] = q
		if strings.TrimSpace(spec.Hint) != "" {
			hints[qid] = strings.TrimSpace(spec.Hint)
		}
	}

	return questions, hints
}
