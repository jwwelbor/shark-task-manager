package routing

import "strings"

// Author identifies a recorded worker execution that produced work a review
// step must remain independent of (REQ-F-023, REQ-F-024).
type Author struct {
	EntityType     string `json:"entity_type,omitempty"`
	EntityKey      string `json:"entity_key,omitempty"`
	Step           string `json:"step,omitempty"`
	Launcher       string `json:"launcher,omitempty"`
	RequestedModel string `json:"requested_model,omitempty"`
	ReportedModel  string `json:"reported_model,omitempty"`
}

// Model returns ReportedModel when non-empty, otherwise RequestedModel (REQ-F-024).
func (a Author) Model() string {
	if m := strings.TrimSpace(a.ReportedModel); m != "" {
		return m
	}
	return strings.TrimSpace(a.RequestedModel)
}

// Family returns the normalized model family for this author, or "" if unknown.
func (a Author) Family() string {
	return NormalizeFamily(a.Model())
}

var claudeTiers = []string{"opus", "sonnet", "haiku", "fable"}

// effortSuffixes are ordered with longer suffixes first so "-xhigh" is matched
// before "-high".
var effortSuffixes = []string{"-xhigh", "-medium", "-none", "-high", "-low", "-max"}

// NormalizeFamily maps a model name or alias to its canonical comparison
// family (REQ-F-024):
//   - Claude tier aliases and full Claude IDs for opus, sonnet, haiku, and
//     fable map to "claude-<tier>".
//   - Any other model maps to its lowercase name with a trailing effort suffix
//     (-none, -low, -medium, -high, -xhigh, -max) removed.
//   - An empty or blank model returns "" (unknown family).
func NormalizeFamily(model string) string {
	name := strings.ToLower(strings.TrimSpace(model))
	if name == "" {
		return ""
	}
	name = stripEffortSuffix(name)
	if tier := matchClaudeTier(name); tier != "" {
		return "claude-" + tier
	}
	return name
}

func stripEffortSuffix(name string) string {
	for _, suffix := range effortSuffixes {
		if len(name) > len(suffix) && strings.HasSuffix(name, suffix) {
			return name[:len(name)-len(suffix)]
		}
	}
	return name
}

func matchClaudeTier(name string) string {
	tokens := strings.FieldsFunc(name, func(r rune) bool {
		return r == '-' || r == '_' || r == '.' || r == '/' || r == '@'
	})
	for _, tok := range tokens {
		for _, tier := range claudeTiers {
			if tok == tier {
				return tier
			}
		}
	}
	return ""
}
