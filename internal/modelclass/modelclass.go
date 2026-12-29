// Package modelclass defines the canonical provider-neutral model capability
// classes shared across config, workflow, sharkdata, routing, runner,
// templates, and CLI packages. It imports stdlib only.
package modelclass

// Model capability class tokens (REQ-F-001).
const (
	Deep     = "deep"
	Balanced = "balanced"
	Fast     = "fast"
)

// All returns the canonical model classes in descending capability order.
func All() []string {
	return []string{Deep, Balanced, Fast}
}

// IsValid reports whether s is one of the canonical lowercase model classes.
func IsValid(s string) bool {
	switch s {
	case Deep, Balanced, Fast:
		return true
	default:
		return false
	}
}
