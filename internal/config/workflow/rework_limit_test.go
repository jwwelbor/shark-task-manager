package workflow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// reworkLimitYAML is a minimal route-based bug workflow whose workflow-level
// and step-level rework_limit lines are supplied by each case.
func reworkLimitYAML(workflowLimit, stepLimit string) string {
	var b strings.Builder
	b.WriteString("start: development\n")
	if workflowLimit != "" {
		b.WriteString("rework_limit: " + workflowLimit + "\n")
	}
	b.WriteString("steps:\n  development:\n    phase: development\n")
	b.WriteString("    outcomes: {pass: code_review, fail: development, blocked: development}\n")
	b.WriteString("  code_review:\n    phase: review\n")
	if stepLimit != "" {
		b.WriteString("    rework_limit: " + stepLimit + "\n")
	}
	b.WriteString("    outcomes: {pass: completed, fail: development, blocked: development}\n")
	b.WriteString("  completed:\n    phase: done\n    terminal: true\n")
	return b.String()
}

// loadReworkLimitWorkflow loads the YAML through the same per-entity directory
// loader the CLI uses for workflow_config.
func loadReworkLimitWorkflow(t *testing.T, yaml string) (*WorkflowConfig, error) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bug.yaml"), []byte(yaml), 0o600))
	mlw, err := LoadMultiLevelWorkflowFromYAMLDir(dir, "")
	if err != nil {
		return nil, err
	}
	return mlw.Bug, nil
}

// TC-004: the ceiling resolves step over workflow over the default of 3, so a
// project can tighten one gate without changing the rest of the workflow.
func TestTC004ReworkLimitResolution(t *testing.T) {
	cases := []struct {
		name                    string
		workflowLimit, stepLimt string
		review, development     int
	}{
		{name: "absent defaults to 3", review: 3, development: 3},
		{name: "workflow value applies to every step", workflowLimit: "5", review: 5, development: 5},
		{name: "step overrides workflow", workflowLimit: "5", stepLimt: "2", review: 2, development: 5},
		{name: "step value without workflow value", stepLimt: "1", review: 1, development: 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadReworkLimitWorkflow(t, reworkLimitYAML(tc.workflowLimit, tc.stepLimt))
			require.NoError(t, err)
			require.NoError(t, ValidateWorkflowForLevel(cfg, "bug"))
			review, err := cfg.ResolveReworkLimit("code_review")
			require.NoError(t, err)
			require.Equal(t, tc.review, review)
			development, err := cfg.ResolveReworkLimit("development")
			require.NoError(t, err)
			require.Equal(t, tc.development, development)
		})
	}
}

// TC-004: an invalid ceiling must neither discard the workflow file (the CLI
// loader would then fall back to the embedded default of 3) nor resolve to any
// number: resolution fails closed and workflow validation reports it, so an
// invalid value can never authorize a rework nobody configured.
func TestTC004ReworkLimitRejectsInvalidValues(t *testing.T) {
	for _, value := range []string{"0", "-1", "three", "2.5", "99999999999999999999", "null", "~"} {
		for _, scope := range []string{"workflow", "step"} {
			t.Run(scope+"="+value, func(t *testing.T) {
				workflowLimit, stepLimit := value, ""
				if scope == "step" {
					workflowLimit, stepLimit = "", value
				}
				cfg, err := loadReworkLimitWorkflow(t, reworkLimitYAML(workflowLimit, stepLimit))
				require.NoError(t, err, "an invalid rework_limit must not discard the workflow file")
				limit, err := cfg.ResolveReworkLimit("code_review")
				require.ErrorContains(t, err, "rework_limit")
				require.Zero(t, limit)
				require.ErrorContains(t, ValidateWorkflowForLevel(cfg, "bug"), "rework_limit")
			})
		}
	}
}

func TestTC004ReworkLimitRejectsCaseVariantNullAndAmbiguousAliases(t *testing.T) {
	for _, tc := range []struct{ name, yaml string }{
		{"workflow case variant null", strings.Replace(reworkLimitYAML("null", ""), "rework_limit:", "Rework_Limit:", 1)},
		{"step case variant null", strings.Replace(reworkLimitYAML("", "null"), "rework_limit:", "Rework_Limit:", 1)},
		{"workflow ambiguous aliases", "start: development\nrework_limit: 2\nRework_Limit: 3\n" + strings.TrimPrefix(reworkLimitYAML("", ""), "start: development\n")},
		{"step ambiguous aliases", strings.Replace(reworkLimitYAML("", "2"), "    rework_limit:", "    rework_limit: 2\n    Rework_Limit:", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadReworkLimitWorkflow(t, tc.yaml)
			require.NoError(t, err)
			_, err = cfg.ResolveReworkLimit("code_review")
			require.ErrorContains(t, err, "rework_limit")
		})
	}
}

// TC-004: a nil workflow (no configured level) still resolves the default.
func TestTC004ReworkLimitNilWorkflowUsesDefault(t *testing.T) {
	var cfg *WorkflowConfig
	limit, err := cfg.ResolveReworkLimit("code_review")
	require.NoError(t, err)
	require.Equal(t, DefaultReworkLimit, limit)
	require.Equal(t, 3, DefaultReworkLimit)
}

// TD-276: planning steps (is_planning: true) cap rework_limit at 3 rounds,
// while preserving tighter step limits and failing closed on invalid limits.
func TestTD276PlanningGatesCapReworkLimitAtThree(t *testing.T) {
	yaml := `start: specification
rework_limit: 5
steps:
  specification: {phase: specification, is_planning: true, rework_limit: 2, outcomes: {pass: task_generation, fail: specification, blocked: specification}}
  task_generation: {phase: decomposition, is_planning: true, outcomes: {pass: task_review, fail: task_generation, blocked: specification}}
  task_review: {phase: review, is_planning: true, rework_limit: 6, outcomes: {pass: code_review, fail: task_generation, blocked: specification}}
  code_review: {phase: review, outcomes: {pass: completed, fail: code_review, blocked: specification}}
  completed: {phase: done, terminal: true}
`
	cfg, err := loadReworkLimitWorkflow(t, yaml)
	require.NoError(t, err)
	require.NoError(t, ValidateWorkflowForLevel(cfg, "feature"))

	for _, tc := range []struct {
		step string
		want int
	}{
		{"task_generation", 3},
		{"task_review", 3},
		{"specification", 2},
		{"code_review", 5},
	} {
		got, err := cfg.ResolveReworkLimit(tc.step)
		require.NoError(t, err, tc.step)
		require.Equal(t, tc.want, got, tc.step)
	}
}

func TestTD276DefaultPlanningGatesResolveThree(t *testing.T) {
	featureDefaults := DefaultFeatureWorkflow()
	for _, step := range []string{"specification", "test_planning", "task_generation", "task_review"} {
		got, err := featureDefaults.ResolveReworkLimit(step)
		require.NoError(t, err, step)
		require.Equal(t, 3, got, "default feature.yaml %s rework_limit", step)
	}
	epicDefaults := DefaultEpicWorkflow()
	got, err := epicDefaults.ResolveReworkLimit("feature_review")
	require.NoError(t, err)
	require.Equal(t, 3, got, "default epic.yaml feature_review rework_limit")
}
