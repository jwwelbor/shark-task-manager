package models

import (
	"encoding/json"
	"fmt"
	"time"
)

// ContextData represents structured resume context for a task
type ContextData struct {
	Progress                *ProgressContext       `json:"progress,omitempty"`
	ImplementationDecisions map[string]string      `json:"implementation_decisions,omitempty"`
	OpenQuestions           []string               `json:"open_questions,omitempty"`
	Blockers                []BlockerContext       `json:"blockers,omitempty"`
	Metadata                map[string]interface{} `json:"metadata,omitempty"` // User-defined fields available to templates
	// BaseCommit is the epic's write-once integration base: the commit its
	// integration_review diff starts from (`git diff <base_commit>..HEAD`).
	BaseCommit string `json:"base_commit,omitempty"`
}

// ProgressContext tracks what's done, what's current, and what remains
type ProgressContext struct {
	CompletedSteps []string `json:"completed_steps,omitempty"`
	CurrentStep    *string  `json:"current_step,omitempty"`
	RemainingSteps []string `json:"remaining_steps,omitempty"`
}

// BlockerContext represents a blocker with type and timestamp
type BlockerContext struct {
	Description  string    `json:"description"`
	BlockerType  string    `json:"blocker_type"`
	BlockedSince time.Time `json:"blocked_since"`
}

// Validate validates the ContextData structure
func (cd *ContextData) Validate() error {
	// Validate blocker types if any
	for _, blocker := range cd.Blockers {
		if blocker.Description == "" {
			return fmt.Errorf("blocker description cannot be empty")
		}
		if blocker.BlockerType == "" {
			return fmt.Errorf("blocker type cannot be empty")
		}
		if blocker.BlockedSince.IsZero() {
			return fmt.Errorf("blocker blocked_since timestamp is required")
		}
	}

	return nil
}

// ToJSON converts ContextData to JSON string
func (cd *ContextData) ToJSON() (string, error) {
	if err := cd.Validate(); err != nil {
		return "", fmt.Errorf("invalid context data: %w", err)
	}
	data, err := json.Marshal(cd)
	if err != nil {
		return "", fmt.Errorf("failed to marshal context data: %w", err)
	}
	return string(data), nil
}

// FromJSON parses JSON string into ContextData
func FromJSON(jsonStr string) (*ContextData, error) {
	if jsonStr == "" {
		return &ContextData{}, nil
	}

	var cd ContextData
	if err := json.Unmarshal([]byte(jsonStr), &cd); err != nil {
		return nil, fmt.Errorf("failed to unmarshal context data: %w", err)
	}

	if err := cd.Validate(); err != nil {
		return nil, fmt.Errorf("invalid context data: %w", err)
	}

	return &cd, nil
}

// Merge merges another ContextData into this one (partial updates)
// Non-nil fields in other will override this object's fields
func (cd *ContextData) Merge(other *ContextData) {
	cd.mergeProgress(other.Progress)

	if other.ImplementationDecisions != nil {
		if cd.ImplementationDecisions == nil {
			cd.ImplementationDecisions = make(map[string]string)
		}
		for k, v := range other.ImplementationDecisions {
			cd.ImplementationDecisions[k] = v
		}
	}

	if other.OpenQuestions != nil {
		cd.OpenQuestions = other.OpenQuestions
	}

	if other.Blockers != nil {
		cd.Blockers = other.Blockers
	}

	if other.BaseCommit != "" {
		cd.BaseCommit = other.BaseCommit
	}

	if other.Metadata != nil {
		if cd.Metadata == nil {
			cd.Metadata = make(map[string]interface{})
		}
		for k, v := range other.Metadata {
			cd.Metadata[k] = v
		}
	}
}

// mergeProgress overlays the non-nil fields of other onto cd.Progress.
func (cd *ContextData) mergeProgress(other *ProgressContext) {
	if other == nil {
		return
	}
	if cd.Progress == nil {
		cd.Progress = &ProgressContext{}
	}
	if other.CompletedSteps != nil {
		cd.Progress.CompletedSteps = other.CompletedSteps
	}
	if other.CurrentStep != nil {
		cd.Progress.CurrentStep = other.CurrentStep
	}
	if other.RemainingSteps != nil {
		cd.Progress.RemainingSteps = other.RemainingSteps
	}
}

// BaseCommitFromContextJSON returns the base_commit stored in a raw
// context_data JSON column, or "" when absent or unparsable.
func BaseCommitFromContextJSON(raw *string) string {
	if raw == nil || *raw == "" {
		return ""
	}
	cd, err := FromJSON(*raw)
	if err != nil {
		return ""
	}
	return cd.BaseCommit
}
