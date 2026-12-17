package template

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// stringifyMetadataValue converts a metadata value of common types to a string
// representation suitable for template placeholders.
// Supports string, int, int64, float64, and bool types.
// Returns empty string for unsupported types or nil values.
func stringifyMetadataValue(value interface{}) string {
	if value == nil {
		return ""
	}
	switch v := value.(type) {
	case string:
		return v
	case float64:
		// JSON numbers are always float64
		if v == float64(int64(v)) {
			return fmt.Sprintf("%d", int64(v))
		}
		return fmt.Sprintf("%g", v)
	case int:
		return fmt.Sprintf("%d", v)
	case int64:
		return fmt.Sprintf("%d", v)
	case bool:
		return fmt.Sprintf("%t", v)
	default:
		return ""
	}
}

// extractContextDataFields parses the context_data JSON string and extracts
// all metadata fields and structured fields into the placeholder map.
// Metadata key-value pairs are flattened using stringifyMetadataValue.
// Structured fields (Progress, OpenQuestions, Blockers, ImplementationDecisions)
// are extracted into well-known placeholder keys.
// Metadata is extracted first; structured fields do NOT overwrite existing keys.
// Gracefully handles nil, empty, or malformed JSON by silently returning.
func extractContextDataFields(contextData *string, placeholders map[string]string) {
	if contextData == nil || *contextData == "" {
		return
	}

	var cd models.ContextData
	if err := json.Unmarshal([]byte(*contextData), &cd); err != nil {
		// Gracefully skip on malformed JSON
		return
	}

	// Step 1: Flatten Metadata key-value pairs (runs first)
	for key, value := range cd.Metadata {
		str := stringifyMetadataValue(value)
		if str != "" {
			placeholders[key] = str
		}
	}

	// Steps 2-5: structured fields never overwrite existing keys.
	setIfAbsent := func(key, value string) {
		if _, exists := placeholders[key]; !exists {
			placeholders[key] = value
		}
	}
	extractProgressFields(cd.Progress, setIfAbsent)
	extractOpenQuestionFields(cd.OpenQuestions, setIfAbsent)
	extractBlockerFields(cd.Blockers, setIfAbsent)
	if len(cd.ImplementationDecisions) > 0 {
		setIfAbsent("decisions_count", fmt.Sprintf("%d", len(cd.ImplementationDecisions)))
	}
}

func extractProgressFields(progress *models.ProgressContext, setIfAbsent func(key, value string)) {
	if progress == nil {
		return
	}
	if progress.CurrentStep != nil {
		setIfAbsent("current_step", *progress.CurrentStep)
	}
	if len(progress.CompletedSteps) > 0 {
		setIfAbsent("completed_steps", strings.Join(progress.CompletedSteps, ", "))
	}
	if len(progress.RemainingSteps) > 0 {
		setIfAbsent("remaining_steps", strings.Join(progress.RemainingSteps, ", "))
	}
	setIfAbsent("completed_steps_count", fmt.Sprintf("%d", len(progress.CompletedSteps)))
	setIfAbsent("remaining_steps_count", fmt.Sprintf("%d", len(progress.RemainingSteps)))
}

func extractOpenQuestionFields(questions []string, setIfAbsent func(key, value string)) {
	if len(questions) == 0 {
		return
	}
	setIfAbsent("open_questions", strings.Join(questions, "; "))
	setIfAbsent("open_questions_count", fmt.Sprintf("%d", len(questions)))
}

func extractBlockerFields(blockers []models.BlockerContext, setIfAbsent func(key, value string)) {
	if len(blockers) == 0 {
		return
	}
	setIfAbsent("blockers_count", fmt.Sprintf("%d", len(blockers)))
	setIfAbsent("latest_blocker", blockers[len(blockers)-1].Description)
}
