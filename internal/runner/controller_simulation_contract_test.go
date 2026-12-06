package runner

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

func TestArchiveStageSimulationMatchesRunMode(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		t.Run(map[bool]string{false: "live", true: "dry_run"}[dryRun], func(t *testing.T) {
			transitioner := &MockTransitioner{GetNextStatusFunc: func(context.Context, string) (*services.NextStatusInfo, error) {
				return &services.NextStatusInfo{CurrentStatus: "cancelled"}, nil
			}}
			actions := &MockActionService{GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
				return &config.PopulatedAction{Action: config.ActionArchive}, nil
			}}
			controller := makeController(t, transitioner, actions, map[string]AgentDispatcher{"": &MockDispatcher{}})
			result, err := controller.Run(context.Background(), "E07-F01-001", RunOptions{DryRun: dryRun})
			if err != nil {
				t.Fatalf("Run returned error: %v", err)
			}
			if len(result.Stages) != 1 {
				t.Fatalf("stages=%d, want one", len(result.Stages))
			}
			stage := result.Stages[0]
			if stage.Simulated != dryRun {
				t.Fatalf("simulated=%v, want %v", stage.Simulated, dryRun)
			}
			if dryRun && stage.ExitCode != nil {
				t.Fatalf("dry-run exit code=%v, want null", *stage.ExitCode)
			}
			if !dryRun && (stage.ExitCode == nil || *stage.ExitCode != 0) {
				t.Fatalf("live exit code=%v, want zero", stage.ExitCode)
			}
		})
	}
}
