package dgate

import (
	"strings"
)

const rulesVersion = "v5"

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
	Enabled           *bool    `toml:"enabled"`
	Mode              string   `toml:"mode"`
	CommentLanguages  []string `toml:"comment_languages"`
	PunctuationWidths []string `toml:"punctuation_widths"`
	Instructions      string   `toml:"instructions"`
	TrueDescription   string   `toml:"true_description"`
	FalseDescription  string   `toml:"false_description"`
	Hint              string   `toml:"hint"`
}

var defaultRuleHints = map[string]string{
	"undocumented_workaround_or_deviation": "Document intentional non-standard workarounds with both an inline English @invariant rationale comment in code and a matching entry in repository docs.",
	"doc_or_spec_contradiction":            "Verify whether the diff contradicts explicit requirements or constants in repository docs, and align or dismiss if intentional.",
	"doc_drift_needs_update":               "Verify whether changed user-facing behavior, flags, or architecture requires updating the corresponding repository docs.",
}

var builtinCloudRules = map[string]noulQuestion{
	"doc_or_spec_contradiction": {
		Type: "noul",
		Instructions: "Does the code in GIT DIFF directly contradict an explicit requirement, " +
			"constant, protocol rule, or invariant stated in the REPOSITORY DOCS section?",
		Criteria: &noulCriteria{
			TrueDescription: "The changed code clearly violates a specific rule, constant, format, " +
				"or invariant explicitly written in the provided repository docs.",
			FalseDescription: "The code aligns with the provided docs, or the docs do not specify " +
				"a conflicting constraint for this change.",
		},
	},
	"doc_drift_needs_update": {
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
	},
	"undocumented_workaround_or_deviation": {
		Type: "noul",
		Instructions: "Does the GIT DIFF introduce a deliberate workaround, weakened safeguard, " +
			"or intentional deviation from standard best practices without BOTH an " +
			"inline English @invariant rationale comment in the code AND a corresponding " +
			"documentation record explaining why the deviation is necessary?",
		Criteria: &noulCriteria{
			TrueDescription: "The diff introduces a non-standard workaround, relaxed check, or deliberate " +
				"deviation from best practices while missing an inline @invariant rationale " +
				"comment explaining why, or missing a corresponding repository doc entry.",
			FalseDescription: "Standard best-practice code, OR an intentional deviation that is clearly " +
				"justified by both an inline English @invariant rationale comment in code and a " +
				"matching explanation in repository docs.",
		},
	},
}

// buildQuestions builds the active Layer 2 semantic question set for the given
// mode ("with_docs" or "no_docs"). Built-in Layer 1 deterministic rule names
// are ignored here so toggling them in config.toml never triggers cloud calls.
func buildQuestions(mode string, userRules map[string]userRuleSpec) (map[string]noulQuestion, map[string]string) {
	hints := make(map[string]string, len(defaultRuleHints))
	for k, v := range defaultRuleHints {
		hints[k] = v
	}

	questions := make(map[string]noulQuestion)
	if mode == "with_docs" {
		for k, q := range builtinCloudRules {
			questions[k] = q
		}
	}

	for qid, spec := range userRules {
		// Layer 1 local rules are evaluated deterministically before Layer 2.
		if localRuleNames[qid] {
			continue
		}
		if spec.Enabled != nil && !*spec.Enabled {
			delete(questions, qid)
			continue
		}
		ruleMode := spec.Mode
		if ruleMode == "" {
			if _, isBuiltin := builtinCloudRules[qid]; isBuiltin {
				ruleMode = "with_docs"
			} else {
				ruleMode = "all"
			}
		}
		if ruleMode != "all" && ruleMode != mode {
			// If a built-in cloud rule is explicitly narrowed away from this mode, remove it.
			delete(questions, qid)
			continue
		}

		instr := strings.TrimSpace(spec.Instructions)
		if instr == "" {
			// Allow opting a built-in cloud rule into another mode (e.g. mode = "all")
			// without restating its instructions.
			if builtin, ok := builtinCloudRules[qid]; ok {
				questions[qid] = builtin
				if strings.TrimSpace(spec.Hint) != "" {
					hints[qid] = strings.TrimSpace(spec.Hint)
				}
			}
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
