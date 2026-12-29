package workflow

import (
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/entitytype"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
)

// KnownLevels lists every entity workflow level shark supports, in the canonical
// display order used by `shark admin workflow list/validate` and any other
// consumer that needs to iterate all levels. Adding a new entity workflow
// requires appending its level name here so every consumer picks it up.
var KnownLevels = []string{
	"epic",
	"feature",
	"task",
	"sprint",
	"bug",
	"change",
	"tech_debt",
	"question",
}

// MultiLevelWorkflow holds workflow configurations for all entity levels.
// Any level may be nil, meaning "use default workflow for that level."
type MultiLevelWorkflow struct {
	Epic     *WorkflowConfig
	Feature  *WorkflowConfig
	Task     *WorkflowConfig
	Sprint   *WorkflowConfig
	Bug      *WorkflowConfig
	Change   *WorkflowConfig
	TechDebt *WorkflowConfig
	Question *WorkflowConfig

	// TemplateDirectory from the workflow file, if present.
	// When non-nil, takes precedence over Config.TemplateDirectory.
	TemplateDirectory *string

	// Sources tracks where each entity workflow was loaded from.
	// Keys: "epic", "feature", "task", "sprint", "bug", "change", "tech_debt"
	// Values: file path (e.g., ".sharkworkflow.json", ".sharkconfig.json") or "default"
	Sources map[string]string

	// HasLegacyTaskKeys is true when legacy top-level status_flow/status_metadata
	// keys coexist with a task_workflow block (either inline or in workflow file).
	HasLegacyTaskKeys bool
}

// GetByType returns the workflow slot for the given entity type, or nil if
// the slot is unset or the entity type is unknown.
//
// Unlike GetWorkflowForLevel, this does NOT fall back to a default — callers
// that need a guaranteed non-nil config should use GetWorkflowForLevel
// instead. This method is the single source of truth for the entity-type →
// slot mapping; other dispatchers (e.g. in internal/config/aliases.go) should
// delegate to it rather than re-enumerating the slot fields.
//
// Parameters:
//   - entityType: one of "epic", "feature", "task", "sprint", "bug",
//     "change", "tech_debt"
//
// Returns:
//   - *WorkflowConfig: the slot value (may be nil)
func (m *MultiLevelWorkflow) GetByType(entityType string) *WorkflowConfig {
	entityType = entitytype.WorkflowLevelOrSelf(entityType)

	switch entityType {
	case "epic":
		return m.Epic
	case "feature":
		return m.Feature
	case "task":
		return m.Task
	case "sprint":
		return m.Sprint
	case "bug":
		return m.Bug
	case "change":
		return m.Change
	case "tech_debt":
		return m.TechDebt
	case "question":
		return m.Question
	}
	return nil
}

// setByType stores wf in the slot for the given entity type. It mirrors
// GetByType's entity-type → slot mapping; extend both together when adding a
// new entity type. Unknown types are ignored.
func (m *MultiLevelWorkflow) setByType(entityType string, wf *WorkflowConfig) {
	entityType = entitytype.WorkflowLevelOrSelf(entityType)

	switch entityType {
	case "epic":
		m.Epic = wf
	case "feature":
		m.Feature = wf
	case "task":
		m.Task = wf
	case "sprint":
		m.Sprint = wf
	case "bug":
		m.Bug = wf
	case "change":
		m.Change = wf
	case "tech_debt":
		m.TechDebt = wf
	case "question":
		m.Question = wf
	}
}

// RawForLevel returns the raw (possibly nil) workflow config for the given
// level. Unlike GetWorkflowForLevel, it does NOT fall back to defaults — a nil
// return means "no custom workflow configured for this level."
//
// Callers can use this to distinguish custom-vs-default sources when rendering
// or validating the multi-level workflow. It is a thin alias for GetByType.
func (m *MultiLevelWorkflow) RawForLevel(level string) *WorkflowConfig {
	return m.GetByType(level)
}

// EntityTypes returns the list of entity-type keys recognized by GetByType.
// Order is stable: epic, feature, task, sprint, bug, change, tech_debt.
//
// Callers that want to iterate every slot (e.g. to build a per-entity map
// and stay in sync as new entity types are added) should range over this
// slice rather than maintaining a parallel list.
func EntityTypes() []string {
	return []string{"epic", "feature", "task", "sprint", "bug", "change", "tech_debt", "question"}
}

// GetWorkflowForLevel returns the workflow config for the given level.
// Falls back to the appropriate default if nil.
//
// Parameters:
//   - level: one of "epic", "feature", "task", "sprint", "bug", "change",
//     "tech_debt"
//
// Returns:
//   - *WorkflowConfig: never nil (falls back to defaults)
func (m *MultiLevelWorkflow) GetWorkflowForLevel(level string) *WorkflowConfig {
	if wf := m.GetByType(level); wf != nil {
		return wf
	}
	return defaultForType(level)
}

// defaultForType returns the hardcoded default workflow for an entity type.
// Unknown types fall back to DefaultWorkflow (the task workflow) to preserve
// historical GetWorkflowForLevel behavior.
func defaultForType(entityType string) *WorkflowConfig {
	entityType = entitytype.WorkflowLevelOrSelf(entityType)

	switch entityType {
	case "epic":
		return DefaultEpicWorkflow()
	case "feature":
		return DefaultFeatureWorkflow()
	case "task":
		return DefaultWorkflow()
	case "sprint":
		return DefaultSprintWorkflow()
	case "bug":
		return DefaultBugWorkflow()
	case "change":
		return DefaultChangeCardWorkflow()
	case "tech_debt":
		return DefaultTechDebtWorkflow()
	case "question":
		return DefaultQuestionWorkflow()
	default:
		return DefaultWorkflow()
	}
}

// validateStepIndependentOf checks REQ-F-022 syntax and entity-level validity
// for every step's independent_of references within a single workflow.
func validateStepIndependentOf(wf *WorkflowConfig) error {
	if wf == nil || len(wf.Steps) == 0 {
		return nil
	}
	for _, name := range sortedStepNames(wf) {
		st := wf.Steps[name]
		if st == nil || len(st.IndependentOf) == 0 {
			continue
		}
		for _, ref := range st.IndependentOf {
			if _, err := routing.NormalizeStepKey(ref); err != nil {
				return &WorkflowValidationError{
					Message: fmt.Sprintf("step %q has invalid independent_of target %q: %v", name, ref, err),
					Fix:     fmt.Sprintf("use <entity>.<step> with a valid entity level on step %q", name),
				}
			}
		}
	}
	return nil
}

// ValidateIndependentOf checks REQ-F-022 across all loaded entity workflows:
// every independent_of reference must have valid <entity>.<step> syntax and
// name an existing step in the target entity workflow.
func (m *MultiLevelWorkflow) ValidateIndependentOf() error {
	if m == nil {
		return nil
	}
	for _, level := range KnownLevels {
		wf := m.GetByType(level)
		if wf == nil || !wf.HasSteps() {
			continue
		}
		if err := m.validateWorkflowIndependentOf(level, wf); err != nil {
			return err
		}
	}
	return nil
}

func (m *MultiLevelWorkflow) validateWorkflowIndependentOf(level string, wf *WorkflowConfig) error {
	for _, name := range sortedStepNames(wf) {
		st := wf.Steps[name]
		if st == nil || len(st.IndependentOf) == 0 {
			continue
		}
		for _, ref := range st.IndependentOf {
			normalized, err := routing.NormalizeStepKey(ref)
			if err != nil {
				return &WorkflowValidationError{
					Message: fmt.Sprintf("%s step %q has invalid independent_of target %q: %v", level, name, ref, err),
					Fix:     fmt.Sprintf("use <entity>.<step> with a valid entity level on %s.%s", level, name),
				}
			}
			targetLevel, targetStep, _ := strings.Cut(normalized, ".")
			targetWF := m.GetWorkflowForLevel(targetLevel)
			if !workflowHasStep(targetWF, targetStep) {
				return &WorkflowValidationError{
					Message: fmt.Sprintf("%s step %q independent_of target %q does not exist in %s workflow", level, name, ref, targetLevel),
					Fix:     fmt.Sprintf("reference an existing step in %s workflow or remove %q from %s.%s independent_of", targetLevel, ref, level, name),
				}
			}
		}
	}
	return nil
}

func workflowHasStep(wf *WorkflowConfig, step string) bool {
	if wf == nil {
		return false
	}
	if wf.HasSteps() {
		_, ok := wf.Steps[step]
		return ok
	}
	if _, ok := wf.StatusMetadata[step]; ok {
		return true
	}
	_, ok := wf.StatusFlow[step]
	return ok
}
