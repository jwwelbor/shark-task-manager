// Package contracts checks that E19-F10 keeps roadmap admission at the shared
// sprint-consumer boundary used by both planning and role-aware pull.
package contracts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTC001_E19F10SharedAdmissionConsumersRemainCentralized(t *testing.T) {
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	matches, err := filepath.Glob(filepath.Join(root, "..", "..", "internal", "services", "sprint_*.go"))
	if err != nil {
		t.Fatalf("glob sprint services: %v", err)
	}
	var builder strings.Builder
	for _, path := range matches {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatalf("read %s: %v", path, readErr)
		}
		builder.Write(content)
		builder.WriteByte('\n')
	}
	source := builder.String()
	for _, want := range []string{
		"func (s *SprintService) AddEntityToSprint", "s.admissionSvc.Evaluate(ctx, input.EntityKey)",
		"func (s *SprintService) BulkAddToSprint", "func (s *SprintService) SelectSprint",
		"filterSprintSelectionAdmission", "func (s *SprintService) GetSprintReadiness",
		"applyReadinessAdmission", "func (s *SprintService) PlanSprint",
		"filterSprintPlanAdmission", "func (s *SprintService) CloseSprintWithCarryover",
		"GetLatestGoalReviewTx",
	} {
		if !strings.Contains(source, want) {
			t.Errorf("E19-F10 shared contract missing %q", want)
		}
	}
}
