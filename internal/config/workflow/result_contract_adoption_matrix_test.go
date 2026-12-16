package workflow

import (
	"sort"
	"testing"
)

// canonicalAdoptionMatrix is architecture.md's "Compatibility and migration"
// 13-entry canonical adoption matrix (T-E34-F05-005), including epic
// `integration_review`.
var canonicalAdoptionMatrix = map[string][]string{
	"bug":      {"repair_plan", "plan_review", "development", "code_review", "qa"},
	"epic":     {"feature_review", "integration_review"},
	"feature":  {"specification", "test_planning", "task_review", "code_review", "qa", "approval"},
	"techDebt": {"triaged", "in_progress"},
	"change":   {"development", "code_review", "qa"},
}

// TestCanonicalAdoptionMatrix_ResolvesGateResultV1 proves every named
// adoption-matrix step resolves result_contract: gate_result_v1 with a
// complete outcome_roles map, and that ValidateWorkflow (which now runs
// ValidateResultContracts) still accepts the shipped bundle.
func TestCanonicalAdoptionMatrix_ResolvesGateResultV1(t *testing.T) {
	mlw, err := LoadMultiLevelWorkflowFromYAMLDir(canonicalWorkflowDir(t), "")
	if err != nil {
		t.Fatalf("failed to load canonical workflows: %v", err)
	}

	slots := map[string]*WorkflowConfig{
		"bug":      mlw.Bug,
		"epic":     mlw.Epic,
		"feature":  mlw.Feature,
		"techDebt": mlw.TechDebt,
		"change":   mlw.Change,
	}

	for slot, steps := range canonicalAdoptionMatrix {
		cfg := slots[slot]
		if cfg == nil {
			t.Fatalf("canonical %s workflow did not load", slot)
		}
		for _, stepName := range steps {
			assertAdoptedStepGateResultV1(t, slot, stepName, cfg)
		}
	}

	for _, named := range []struct {
		label string
		cfg   *WorkflowConfig
	}{
		{"bug", mlw.Bug}, {"epic", mlw.Epic}, {"feature", mlw.Feature},
		{"tech-debt", mlw.TechDebt}, {"change", mlw.Change},
	} {
		if errs := named.cfg.ValidateResultContracts(); len(errs) != 0 {
			t.Errorf("%s workflow result_contract validation failed: %v", named.label, errs)
		}
	}
}

// assertAdoptedStepGateResultV1 checks one adoption-matrix step resolves
// gate_result_v1 with an outcome_roles map that exactly covers its outcomes.
func assertAdoptedStepGateResultV1(t *testing.T, slot, stepName string, cfg *WorkflowConfig) {
	t.Helper()
	st, ok := cfg.GetStep(stepName)
	if !ok || st == nil {
		t.Errorf("%s.%s: step not found", slot, stepName)
		return
	}
	if st.ResultContract != ResultContractGateResultV1 {
		t.Errorf("%s.%s: expected result_contract %q, got %q", slot, stepName, ResultContractGateResultV1, st.ResultContract)
	}
	if len(st.OutcomeRoles) != len(st.Outcomes) {
		t.Errorf("%s.%s: outcome_roles (%d) does not exactly cover outcomes (%d): roles=%#v outcomes=%#v",
			slot, stepName, len(st.OutcomeRoles), len(st.Outcomes), st.OutcomeRoles, st.Outcomes)
	}
	for outcome := range st.Outcomes {
		if _, ok := st.OutcomeRoles[outcome]; !ok {
			t.Errorf("%s.%s: outcome_roles missing entry for outcome %q", slot, stepName, outcome)
		}
	}
}

// TestCanonicalAdoptionMatrix_OtherStepsStayLegacy proves every step NOT
// named in the adoption matrix stays "legacy" (REQ-F-006: "Other steps
// remain legacy unless a later versioned migration names them") — a
// migration typo that accidentally opts in an extra step, or a step this
// task should have migrated but silently skipped, both surface here.
func TestCanonicalAdoptionMatrix_OtherStepsStayLegacy(t *testing.T) {
	mlw, err := LoadMultiLevelWorkflowFromYAMLDir(canonicalWorkflowDir(t), "")
	if err != nil {
		t.Fatalf("failed to load canonical workflows: %v", err)
	}
	slots := map[string]*WorkflowConfig{
		"epic":     mlw.Epic,
		"feature":  mlw.Feature,
		"task":     mlw.Task,
		"bug":      mlw.Bug,
		"change":   mlw.Change,
		"techDebt": mlw.TechDebt,
		"sprint":   mlw.Sprint,
	}
	for slot, cfg := range slots {
		if cfg == nil {
			continue
		}
		assertNonAdoptedStepsLegacy(t, slot, cfg)
	}
}

// assertNonAdoptedStepsLegacy checks every step of cfg outside the adoption
// matrix keeps a legacy/omitted result_contract.
func assertNonAdoptedStepsLegacy(t *testing.T, slot string, cfg *WorkflowConfig) {
	t.Helper()
	adopted := make(map[string]bool)
	for _, name := range canonicalAdoptionMatrix[slot] {
		adopted[name] = true
	}
	names := make([]string, 0, len(cfg.Steps))
	for name := range cfg.Steps {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		st := cfg.Steps[name]
		if st == nil || adopted[name] {
			continue
		}
		if st.ResultContract != "" && st.ResultContract != ResultContractLegacy {
			t.Errorf("%s.%s: not in the canonical adoption matrix but result_contract is %q (expected legacy/omitted)", slot, name, st.ResultContract)
		}
	}
}
