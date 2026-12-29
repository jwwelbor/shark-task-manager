// Package routing implements pure model-route parsing, configuration
// validation, shipped defaults, and deterministic route resolution with no
// filesystem, network, or database I/O.
package routing

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/jwwelbor/shark-task-manager/internal/entitytype"
	"github.com/jwwelbor/shark-task-manager/internal/modelclass"
)

// Launcher identifiers supported by Shark routing (REQ-F-003).
const (
	LauncherClaude = "claude"
	LauncherCodex  = "codex"
	LauncherAgy    = "agy"
)

// MaxModelLength is the maximum permitted length of a model token (REQ-F-003).
const MaxModelLength = 128

// Route identifies a launcher and optional model (<launcher>:<model>, or bare
// launcher when produced by a legacy workflow step without a model).
type Route struct {
	Launcher string `json:"launcher"`
	Model    string `json:"model,omitempty"`
}

// String returns the canonical string form of r.
func (r Route) String() string {
	if r.Model == "" {
		return r.Launcher
	}
	return r.Launcher + ":" + r.Model
}

// IsZero reports whether r has neither a launcher nor a model.
func (r Route) IsZero() bool { return r.Launcher == "" && r.Model == "" }

// Target is either a model class or a direct <launcher>:<model> route.
type Target struct {
	Class string `json:"class,omitempty"`
	Route Route  `json:"route,omitempty"`
}

// IsClass reports whether t selects a model class.
func (t Target) IsClass() bool { return t.Class != "" }

// IsZero reports whether t is unset.
func (t Target) IsZero() bool { return t.Class == "" && t.Route.IsZero() }

// String returns the canonical string representation of t.
func (t Target) String() string {
	if t.Class != "" {
		return t.Class
	}
	return t.Route.String()
}

// IsValidLauncher reports whether s is a supported launcher identifier.
func IsValidLauncher(s string) bool {
	switch s {
	case LauncherClaude, LauncherCodex, LauncherAgy:
		return true
	default:
		return false
	}
}

// LauncherFromProvider maps legacy workflow provider spellings to a canonical
// launcher identifier. Empty provider defaults to claude.
func LauncherFromProvider(provider string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "", "anthropic", LauncherClaude:
		return LauncherClaude, nil
	case "openai", LauncherCodex:
		return LauncherCodex, nil
	case LauncherAgy:
		return LauncherAgy, nil
	default:
		return "", fmt.Errorf("unknown provider %q", provider)
	}
}

// ProviderForLauncher maps a canonical launcher identifier back to the
// backward-compatible provider vocabulary (TD-04).
func ProviderForLauncher(launcher string) string {
	switch launcher {
	case LauncherClaude:
		return "anthropic"
	case LauncherCodex:
		return "openai"
	case LauncherAgy:
		return "agy"
	default:
		return launcher
	}
}

// ParseRoute parses and validates a strict <launcher>:<model> route token.
// Bare launchers are rejected (legacy steps without a model build bare routes
// inside Resolve directly per REQ-F-003).
func ParseRoute(raw string) (Route, error) {
	colon := strings.IndexByte(raw, ':')
	if colon < 0 {
		return Route{}, fmt.Errorf("invalid route %q: expected <launcher>:<model>", raw)
	}
	launcher := raw[:colon]
	model := raw[colon+1:]
	if !IsValidLauncher(launcher) {
		return Route{}, fmt.Errorf("invalid route %q: unknown launcher %q", raw, launcher)
	}
	if err := validateModelToken(model); err != nil {
		return Route{}, fmt.Errorf("invalid route %q: %w", raw, err)
	}
	return Route{Launcher: launcher, Model: model}, nil
}

func validateModelToken(model string) error {
	if len(model) == 0 || len(model) > MaxModelLength {
		return fmt.Errorf("model length must be 1..%d bytes", MaxModelLength)
	}
	for _, r := range model {
		if !isAllowedModelRune(r) {
			return fmt.Errorf("model contains disallowed character %q", r)
		}
	}
	return nil
}

func isAllowedModelRune(r rune) bool {
	if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
		return true
	}
	return strings.ContainsRune(".-_/+@", r)
}

// ParseTarget parses either a valid model class or a strict <launcher>:<model> route.
func ParseTarget(raw string) (Target, error) {
	if modelclass.IsValid(raw) {
		return Target{Class: raw}, nil
	}
	r, err := ParseRoute(raw)
	if err != nil {
		return Target{}, fmt.Errorf("invalid route target %q: must be a class (%s) or <launcher>:<model>",
			raw, strings.Join(modelclass.All(), ", "))
	}
	return Target{Route: r}, nil
}

// NormalizeStepKey validates and normalizes an "<entity>.<step>" key using
// entitytype.NormalizeWorkflowLevel.
func NormalizeStepKey(raw string) (string, error) {
	dot := strings.IndexByte(raw, '.')
	if dot <= 0 || dot == len(raw)-1 || strings.IndexByte(raw[dot+1:], '.') >= 0 {
		return "", fmt.Errorf("invalid step key %q: expected <entity>.<step>", raw)
	}
	entityPart := raw[:dot]
	stepPart := raw[dot+1:]
	if entityPart != strings.TrimSpace(entityPart) || stepPart != strings.TrimSpace(stepPart) {
		return "", fmt.Errorf("invalid step key %q: whitespace not allowed", raw)
	}
	level, ok := entitytype.NormalizeWorkflowLevel(entityPart)
	if !ok {
		return "", fmt.Errorf("invalid step key %q: unknown entity level %q", raw, entityPart)
	}
	if err := validateStepName(stepPart); err != nil {
		return "", fmt.Errorf("invalid step key %q: %w", raw, err)
	}
	return level + "." + stepPart, nil
}

func validateStepName(step string) error {
	for _, r := range step {
		if r == 0 || unicode.IsSpace(r) || r < 0x20 || r == 0x7f {
			return fmt.Errorf("step name contains disallowed character %q", r)
		}
	}
	return nil
}
