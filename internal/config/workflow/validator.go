package workflow

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/modelclass"
)

// WorkflowValidationError represents a workflow configuration validation error
type WorkflowValidationError struct {
	Message string
	Fix     string // Suggested fix for the error
}

func (e *WorkflowValidationError) Error() string {
	if e.Fix != "" {
		return fmt.Sprintf("%s. Fix: %s", e.Message, e.Fix)
	}
	return e.Message
}

// ValidateWorkflow validates workflow configuration for correctness
//
// Validation rules (REQ-F-002):
// 1. Required special statuses (_start_, _complete_) must be defined
// 2. All status references in transitions must be defined
// 3. All statuses must be reachable from _start_ statuses
// 4. All statuses must have a path to _complete_ statuses
// 5. No circular references with no terminal path
//
// Returns:
// - nil if workflow is valid
// - WorkflowValidationError with actionable message and fix suggestion if invalid
func ValidateWorkflow(workflow *WorkflowConfig) error {
	return validateWorkflowForLevel(workflow, "task")
}

// ValidateWorkflowForLevel validates a workflow in the context of its entity
// level. Sprint lifecycle phase selectors are only meaningful for sprint
// workflows; other levels may legitimately have several review/execution
// steps without a primary designation.
func ValidateWorkflowForLevel(workflow *WorkflowConfig, level string) error {
	return validateWorkflowForLevel(workflow, level)
}

func validateWorkflowForLevel(workflow *WorkflowConfig, level string) error {
	if workflow == nil {
		return &WorkflowValidationError{
			Message: "workflow config is nil",
			Fix:     "provide a valid workflow configuration",
		}
	}

	// Rule 1: Check for required special statuses
	if err := validateSpecialStatuses(workflow); err != nil {
		return err
	}

	// Rule 2: Check all status references are defined
	if err := validateStatusReferences(workflow); err != nil {
		return err
	}

	// Rule 3: Check all statuses are reachable from _start_
	if err := validateReachability(workflow); err != nil {
		return err
	}

	// Rule 4: Check all statuses have path to _complete_
	if err := validateTerminalPaths(workflow); err != nil {
		return err
	}

	// E42-F02: a declared rework_limit must be a positive integer.
	if err := validateReworkLimits(workflow); err != nil {
		return err
	}

	// Rule 5: Route-based (steps:) specific checks (E35-F06). The legacy-map
	// rules above already cover reachability/terminal-paths via the derived
	// maps; these add the checks only the route-based schema can express.
	if err := validateRouteBased(workflow, level); err != nil {
		return err
	}

	return nil
}

// validateRouteBased runs the checks specific to the consolidated steps: schema
// (E35-F06): the start step exists, every workable step defines the core
// outcome vocabulary with targets that resolve to real steps (D7), and no old
// status alias is claimed by two steps. It is a no-op for legacy workflows.
func validateRouteBased(workflow *WorkflowConfig, level string) error {
	if !workflow.HasSteps() {
		return nil
	}

	if err := validateRouteStart(workflow); err != nil {
		return err
	}

	// Core outcomes present + outcome targets resolve to real steps (D7).
	if errs := workflow.ValidateCoreOutcomes(); len(errs) > 0 {
		return &WorkflowValidationError{
			Message: errs[0].Error(),
			Fix:     "every non-terminal, non-parking step must define pass/fail/blocked outcomes, each targeting a defined step",
		}
	}

	// REQ-F-006: result_contract/outcome_roles schema-level invariants.
	if errs := workflow.ValidateResultContracts(); len(errs) > 0 {
		return &WorkflowValidationError{
			Message: errs[0].Error(),
			Fix:     "set result_contract to legacy or gate_result_v1, and for gate_result_v1 declare outcome_roles with exactly one supported role per configured outcome",
		}
	}
	// REQ-F-004: step class validity and mutual exclusion with provider/model.
	if err := validateStepClasses(workflow); err != nil {
		return err
	}
	// REQ-F-022: independent_of reference syntax and entity-level validation.
	if err := validateStepIndependentOf(workflow); err != nil {
		return err
	}

	if err := validateBugRouteForLevel(workflow, level); err != nil {
		return err
	}
	return validateRouteDesignations(workflow, level)
}

// validateStepClasses enforces REQ-F-004 on every route-based step: class,
// when set, must be a valid modelclass value and cannot be combined with
// provider or model.
func validateStepClasses(workflow *WorkflowConfig) error {
	if workflow == nil || len(workflow.Steps) == 0 {
		return nil
	}
	for _, name := range sortedStepNames(workflow) {
		st := workflow.Steps[name]
		if st == nil || st.Class == "" {
			continue
		}
		if !modelclass.IsValid(st.Class) {
			return &WorkflowValidationError{
				Message: fmt.Sprintf("step %q has unknown class %q (must be one of: %s)", name, st.Class, strings.Join(modelclass.All(), ", ")),
				Fix:     fmt.Sprintf("set class on step %q to one of: %s", name, strings.Join(modelclass.All(), ", ")),
			}
		}
		if strings.TrimSpace(st.Provider) != "" || strings.TrimSpace(st.Model) != "" {
			return &WorkflowValidationError{
				Message: fmt.Sprintf("step %q cannot set class %q together with provider or model", name, st.Class),
				Fix:     fmt.Sprintf("remove provider/model or remove class on step %q", name),
			}
		}
	}
	return nil
}

// validateRouteDesignations checks that aliases, primary designations,
// terminal progress exclusion and parking actions are unambiguous.
func validateRouteDesignations(workflow *WorkflowConfig, level string) error {
	// No old-status alias may be claimed by two steps.
	if _, aliasErrs := workflow.AliasMap(); len(aliasErrs) > 0 {
		return &WorkflowValidationError{
			Message: aliasErrs[0].Error(),
			Fix:     "give each old status name a single alias home (one step's aliases: list)",
		}
	}

	// Ambiguity is a config problem, not a runtime-pick problem: when a
	// semantic selection has several candidates, exactly one must be tagged
	// primary: true (see selectors.go).
	if err := validatePrimaryDesignations(workflow, level == "sprint"); err != nil {
		return err
	}

	// A workflow with several terminal statuses must mark every one that
	// isn't the canonical "real" terminal as excluded from progress, or
	// progress/readiness consumers will silently credit an abandonment
	// terminal (e.g. a custom "cancelled"-like status) as satisfied (TD-153).
	if err := validateTerminalProgressExclusion(workflow); err != nil {
		return err
	}

	// A parking step's resume target is computed from history; combining it
	// with action: advance_status would route through the positional
	// StatusFlow view and reproduce the blocked-routing bug PR #103 fixed.
	if err := validateParkingActions(workflow); err != nil {
		return err
	}

	return nil
}

func validateBugRouteForLevel(workflow *WorkflowConfig, level string) error {
	if level != "bug" {
		return nil
	}
	return validateBugEvidenceRoutes(workflow)
}

func validateRouteStart(workflow *WorkflowConfig) error {
	// Start step is mandatory for route-based workflows (guide §6) and must
	// point at a defined step.
	if workflow.Start == "" {
		return &WorkflowValidationError{
			Message: "route-based workflow (steps:) is missing a start: step",
			Fix:     "add a start: field naming the initial step (e.g. start: draft)",
		}
	}
	if _, ok := workflow.GetStep(workflow.Start); !ok {
		return &WorkflowValidationError{
			Message: fmt.Sprintf("start step %q is not defined in steps", workflow.Start),
			Fix:     fmt.Sprintf("add a %q step or point start: at an existing step", workflow.Start),
		}
	}

	return nil
}

// validateBugEvidenceRoutes rejects routes whose target alone cannot distinguish
// an evidence-bearing success from rework. Same-role sharing is permitted.
func validateBugEvidenceRoutes(w *WorkflowConfig) error {
	for _, name := range []string{"development", "code_review", "qa"} {
		resolved := w.ResolveAlias(name)
		if !strings.EqualFold(resolved, name) {
			return &WorkflowValidationError{Message: fmt.Sprintf("bug evidence gate %q is renamed to %q", name, resolved), Fix: "retain the canonical gate name until renamed gate semantics are supported"}
		}
	}
	for name, step := range w.Steps {
		if step == nil {
			continue
		}
		if err := validateBugStepRoutes(w, name, step); err != nil {
			return err
		}
	}
	return nil
}

func validateBugStepRoutes(w *WorkflowConfig, name string, step *Step) error {
	if (bugEvidenceBearingGate(name) || strings.EqualFold(name, "research")) && name != strings.ToLower(name) {
		return &WorkflowValidationError{Message: fmt.Sprintf("bug gate %q uses unsupported capitalization", name), Fix: "use the canonical lowercase gate name"}
	}
	if (strings.EqualFold(name, "research") || strings.EqualFold(step.Phase, "research")) && w.GetResultContract(name) == ResultContractLegacy {
		if _, ok := step.Outcomes["pass"]; !ok {
			return &WorkflowValidationError{Message: "legacy bug research has no pass outcome", Fix: "configure a pass outcome for the research success route"}
		}
	}
	if w.GetResultContract(name) != ResultContractGateResultV1 || !bugEvidenceBearingGate(name) {
		return nil
	}
	return rejectSharedBugTargets(w, name, step)
}

func rejectSharedBugTargets(w *WorkflowConfig, name string, step *Step) error {
	for success, target := range step.Outcomes {
		if step.OutcomeRoles[success] != "success" {
			continue
		}
		for outcome, other := range step.Outcomes {
			role := step.OutcomeRoles[outcome]
			if (role == "route_rework" || role == "kickback_rework") && strings.EqualFold(w.ResolveAlias(target), w.ResolveAlias(other)) {
				return &WorkflowValidationError{Message: fmt.Sprintf("bug step %q sends success %q and rework %q to the same target %q", name, success, outcome, target), Fix: "route success and rework to distinct targets"}
			}
		}
	}
	return nil
}

func bugEvidenceBearingGate(name string) bool {
	switch strings.ToLower(name) {
	case "development", "code_review", "qa":
		return true
	default:
		return false
	}
}

// ValidateBugEvidenceRoutes is also used before bug worker dispatch.
func ValidateBugEvidenceRoutes(w *WorkflowConfig) error {
	if w == nil || !w.HasSteps() {
		return nil
	}
	return validateBugEvidenceRoutes(w)
}

// validatePrimaryDesignations enforces the designation rule for the semantic
// selections Shark performs against a workflow: with one candidate the choice
// is trivial; with several, exactly one candidate must be tagged
// primary: true. Checked selections:
//   - aggregation steps — the reopen target (PrimaryAggregationStatus)
//   - the "planning", "execution", and "review" phases — sprint lifecycle
//     phase selections (StatusForPhase)
//   - the done-phase, non-terminal sprint close target (CompletedSprintStatus)
//   - terminal steps — the archive endpoint (ArchiveTerminalStatus); when
//     action: archive terminals exist, only that subset must be unambiguous
//
// Each check consumes the same derived candidate set and the same designate
// rule the runtime selector uses, so validate-time and runtime can never
// disagree about what is ambiguous.
func validatePrimaryDesignations(workflow *WorkflowConfig, sprintLifecycle bool) error {
	if err := requireDesignation(workflow, "aggregation (reopen-target)", workflow.SpecialStatuses[AggregationStatusKey]); err != nil {
		return err
	}

	if sprintLifecycle {
		for _, phase := range []string{"planning", "execution", "review"} {
			if err := requireDesignation(workflow, fmt.Sprintf("%q-phase", phase), workflow.GetStatusesByPhase(phase)); err != nil {
				return err
			}
		}
		if err := requireDesignation(workflow, "completed (done-phase, non-terminal)", workflow.completedSprintCandidates()); err != nil {
			return err
		}
	}

	if archival := workflow.archiveActionTerminals(); len(archival) > 0 {
		return requireDesignation(workflow, "archive terminal", archival)
	}
	return requireDesignation(workflow, "terminal", workflow.SpecialStatuses[CompleteStatusKey])
}

// validateTerminalProgressExclusion enforces the ExcludeFromProgress contract
// that internal/progress, feature/epic progress, and sprint-readiness (TD-153,
// from the B058 review) all rely on: bare IsTerminalStatus is read as "done"
// unless a status opts out via exclude_from_progress. With a single terminal
// status there is nothing to disambiguate. With several, the archive-terminal
// designation (ArchiveTerminalStatus — already validated unambiguous above)
// names the one true completion terminal; every other terminal status must
// carry exclude_from_progress: true, or a custom abandonment-style terminal
// (e.g. a "cancelled" status that forgot the flag) would be silently credited
// as satisfied everywhere progress is computed.
func validateTerminalProgressExclusion(workflow *WorkflowConfig) error {
	terminals := workflow.SpecialStatuses[CompleteStatusKey]
	if len(terminals) <= 1 {
		return nil
	}

	canonical, err := workflow.ArchiveTerminalStatus()
	if err != nil {
		// No candidate, or still ambiguous: validatePrimaryDesignations above
		// already reported the ambiguous case; nothing further to check here.
		return nil
	}

	for _, name := range terminals {
		if strings.EqualFold(name, canonical) {
			continue
		}
		if st, ok := workflow.GetStep(name); ok && st != nil && st.ExcludeFromProgress {
			continue
		}
		return &WorkflowValidationError{
			Message: fmt.Sprintf("terminal step %q is not the canonical completion terminal (%q) and is missing exclude_from_progress: true — progress, feature/epic rollups, and sprint readiness treat any bare terminal status as satisfied", name, canonical),
			Fix:     fmt.Sprintf("add exclude_from_progress: true to %q if it represents abandonment (cancelled, wont_fix, …), or tag it primary: true instead of %q if it is actually the success terminal", name, canonical),
		}
	}
	return nil
}

// validateParkingActions rejects parking steps whose action is advance_status:
// parking steps resume from history, never from the static outcome graph.
func validateParkingActions(workflow *WorkflowConfig) error {
	for _, name := range sortedStepNames(workflow) {
		st := workflow.Steps[name]
		if st != nil && st.Parking && strings.EqualFold(st.Action, action.ActionAdvanceStatus) {
			return &WorkflowValidationError{
				Message: fmt.Sprintf("parking step %q must not use action: advance_status (a parking step's resume target comes from history, not the outcome graph)", name),
				Fix:     fmt.Sprintf("use action: pause (or check_or_resume) on %q, or remove parking: true", name),
			}
		}
	}
	return nil
}

// sortedStepNames returns the workflow's step names in sorted order for
// deterministic validation output.
func sortedStepNames(workflow *WorkflowConfig) []string {
	names := make([]string, 0, len(workflow.Steps))
	for name := range workflow.Steps {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// requireDesignation applies the runtime designation rule (designate) to one
// candidate set and translates an ambiguity into a validation error. A
// missing candidate set is fine at validate time — there is simply nothing to
// select.
func requireDesignation(workflow *WorkflowConfig, kind string, candidates []string) error {
	_, err := workflow.designate(kind, candidates)
	var ambiguous *AmbiguousSelectionError
	if !errors.As(err, &ambiguous) {
		return nil
	}
	if len(ambiguous.Primaries) > 1 {
		return &WorkflowValidationError{
			Message: fmt.Sprintf("ambiguous %s selection: multiple steps tagged primary (%s)", kind, strings.Join(ambiguous.Primaries, ", ")),
			Fix:     "keep primary: true on exactly one of these steps, then run 'shark admin workflow validate'",
		}
	}
	return &WorkflowValidationError{
		Message: fmt.Sprintf("ambiguous %s selection: %d candidate steps (%s) and none is tagged primary", kind, len(ambiguous.Candidates), strings.Join(ambiguous.Candidates, ", ")),
		Fix:     "tag exactly one of these steps with primary: true, then run 'shark admin workflow validate'",
	}
}

// ValidateTransition checks if a status transition is valid according to workflow
// This is used at runtime when updating task status
//
// Returns:
// - nil if transition is valid
// - ValidationError with current status, attempted status, and valid next statuses
func ValidateTransition(workflow *WorkflowConfig, fromStatus, toStatus string) error {
	// Check if fromStatus exists in workflow (case-insensitive)
	var validNext []string
	for key, targets := range workflow.StatusFlow {
		if strings.EqualFold(key, fromStatus) {
			validNext = targets
			break
		}
	}
	if validNext == nil {
		return &WorkflowValidationError{
			Message: fmt.Sprintf("status '%s' is not defined in workflow", fromStatus),
			Fix:     "add this status to workflow config or use --force to override",
		}
	}

	// Check if toStatus is in valid next statuses (case-insensitive)
	for _, valid := range validNext {
		if strings.EqualFold(valid, toStatus) {
			return nil // Valid transition
		}
	}

	// Invalid transition
	if len(validNext) == 0 {
		return &WorkflowValidationError{
			Message: fmt.Sprintf("cannot transition from '%s' (terminal status)", fromStatus),
			Fix:     "use --force to override workflow validation",
		}
	}

	return &WorkflowValidationError{
		Message: fmt.Sprintf("invalid transition from '%s' to '%s'", fromStatus, toStatus),
		Fix:     fmt.Sprintf("valid transitions from '%s': %s. Use --force to override", fromStatus, strings.Join(validNext, ", ")),
	}
}
