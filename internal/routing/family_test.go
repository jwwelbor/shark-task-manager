package routing_test

import (
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/stretchr/testify/assert"
)

func TestTC09_NormalizeFamily_ClaudeTiersAndSuffixes(t *testing.T) {
	tests := []struct {
		name  string
		model string
		want  string
	}{
		// All 4 Claude tiers (REQ-F-024, TC-09)
		{name: "opus alias", model: "opus", want: "claude-opus"},
		{name: "claude opus 5.5", model: "claude-opus-5-5", want: "claude-opus"},
		{name: "claude opus dated", model: "claude-opus-4-5-20250929", want: "claude-opus"},
		{name: "claude opus 9.9", model: "claude-opus-9-9", want: "claude-opus"},
		{name: "fixture opus", model: "fixture-opus", want: "claude-opus"},
		{name: "uppercase opus", model: "CLAUDE-OPUS-4-6", want: "claude-opus"},
		{name: "sonnet alias", model: "sonnet", want: "claude-sonnet"},
		{name: "sonnet alt", model: "sonnet-alt", want: "claude-sonnet"},
		{name: "claude 3.5 sonnet", model: "claude-3-5-sonnet-20241022", want: "claude-sonnet"},
		{name: "haiku alias", model: "haiku", want: "claude-haiku"},
		{name: "claude haiku", model: "claude-haiku-4-5", want: "claude-haiku"},
		{name: "fable alias", model: "fable", want: "claude-fable"},
		{name: "claude fable", model: "claude-fable-1", want: "claude-fable"},
		// Effort suffix stripping on non-Claude models
		{name: "fixture sol plain", model: "fixture-sol", want: "fixture-sol"},
		{name: "fixture sol xhigh", model: "fixture-sol-xhigh", want: "fixture-sol"},
		{name: "gemini high", model: "gemini-4-neon-high", want: "gemini-4-neon"},
		{name: "gemini xhigh", model: "gemini-4-neon-xhigh", want: "gemini-4-neon"},
		{name: "gemini none", model: "gemini-4-neon-none", want: "gemini-4-neon"},
		{name: "gemini low", model: "gemini-4-neon-low", want: "gemini-4-neon"},
		{name: "gemini medium", model: "gemini-4-neon-medium", want: "gemini-4-neon"},
		{name: "gemini max", model: "gemini-4-neon-max", want: "gemini-4-neon"},
		{name: "mixed case effort", model: "Gemini-4-Neon-XHigh", want: "gemini-4-neon"},
		{name: "codex plain", model: "gpt-5.3-codex", want: "gpt-5.3-codex"},
		{name: "codex high", model: "gpt-5.3-codex-high", want: "gpt-5.3-codex"},
		// Negative / boundary cases
		{name: "non-claude substring opus", model: "octopus", want: "octopus"},
		{name: "empty model unknown", model: "", want: ""},
		{name: "whitespace model unknown", model: "   ", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, routing.NormalizeFamily(tt.model))
		})
	}
}

func TestTC09_AuthorFamilyPrecedence(t *testing.T) {
	t.Run("reported_model overrides requested_model", func(t *testing.T) {
		a := routing.Author{
			Launcher:       "claude",
			RequestedModel: "sonnet",
			ReportedModel:  "claude-opus-4-6",
		}
		assert.Equal(t, "claude-opus", a.Family())
	})

	t.Run("falls back to requested_model when reported_model blank", func(t *testing.T) {
		a := routing.Author{
			Launcher:       "claude",
			RequestedModel: "sonnet",
			ReportedModel:  "  ",
		}
		assert.Equal(t, "claude-sonnet", a.Family())
	})

	t.Run("both empty yields unknown family", func(t *testing.T) {
		a := routing.Author{Launcher: "claude"}
		assert.Equal(t, "", a.Family())
	})
}
