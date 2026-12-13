package runner

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestCaptureDispatchEnabled_IncludesReviewUnitsFileOnly(t *testing.T) {
	t.Setenv("DEEP_REVIEW_SKILL_DIR", "")
	ctrl, err := NewRunController(RunControllerDeps{
		Transitioner: &MockTransitioner{},
		ActionSvc:    &MockActionService{},
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers:  map[string]AgentDispatcher{"": &MockDispatcher{}},
	})
	require.NoError(t, err)

	unitsOnlyStage := spawnStage{
		stageRun: stageRun{
			status: "code_review",
			opts:   RunOptions{EntityType: "bug", ReviewUnitsFile: "/tmp/units.json"},
		},
	}
	require.True(t, ctrl.captureDispatchEnabled(unitsOnlyStage))

	plainStage := spawnStage{
		stageRun: stageRun{
			status: "code_review",
			opts:   RunOptions{EntityType: "bug"},
		},
	}
	require.False(t, ctrl.captureDispatchEnabled(plainStage))
}

type captureRejectionCase struct {
	name, skillEnv, status string
	terminal               bool
	opts                   RunOptions
	wantErr                string
}

func assertCaptureRejectedBeforeDispatch(t *testing.T, tc captureRejectionCase) {
	t.Helper()
	t.Setenv("DEEP_REVIEW_SKILL_DIR", tc.skillEnv)
	dispatched := false
	step := b099Step(tc.status, map[string]string{"pass": "completed"}, "completed")
	step.info.IsTerminal = tc.terminal
	ctrl, err := NewRunController(RunControllerDeps{
		Transitioner: &b099Transitioner{reads: []b099Read{step}},
		ActionSvc:    b110DispatchActions(tc.status, "", ""),
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers: map[string]AgentDispatcher{
			"": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
				dispatched = true
				return &DispatchResult{Stdout: "RECOMMENDED OUTCOME: pass"}, nil
			}},
		},
	})
	require.NoError(t, err)
	_, err = ctrl.Run(context.Background(), "B001", tc.opts)
	require.Error(t, err)
	require.Contains(t, err.Error(), tc.wantErr)
	require.False(t, dispatched, "dispatcher must not run when capture prerequisites fail")
}

func TestOpenRunRejectsExplicitCaptureInputsBeforeDispatch(t *testing.T) {
	skillDir, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	unitsFile := filepath.Join(t.TempDir(), "units.json")
	require.NoError(t, os.WriteFile(unitsFile, []byte(`{"a":[]}`), 0o600))

	cases := []captureRejectionCase{
		{"rejects dry-run with review-units-file", skillDir, "code_review", false, RunOptions{EntityType: "bug", ReviewUnitsFile: unitsFile, DryRun: true}, "dry-run"},
		{"rejects non-bug entity", skillDir, "code_review", false, RunOptions{EntityType: "feature", ReviewUnitsFile: unitsFile}, "bug"},
		{"rejects non-code_review status", skillDir, "development", false, RunOptions{EntityType: "bug", ReviewUnitsFile: unitsFile}, "code_review"},
		{"rejects terminal status before already_terminal shortcut", skillDir, "completed", true, RunOptions{EntityType: "bug", ReviewUnitsFile: unitsFile}, "code_review"},
		{"rejects missing DEEP_REVIEW_SKILL_DIR", "", "code_review", false, RunOptions{EntityType: "bug", ReviewUnitsFile: unitsFile}, "DEEP_REVIEW_SKILL_DIR"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertCaptureRejectedBeforeDispatch(t, tc)
		})
	}
}

func TestAdvanceLoopClearsOneShotCaptureOptions(t *testing.T) {
	t.Setenv("DEEP_REVIEW_SKILL_DIR", "")
	ctrl, err := NewRunController(RunControllerDeps{
		Transitioner: &b099Transitioner{
			reads: []b099Read{b099Step("qa", map[string]string{"pass": "completed"}, "completed")},
		},
		ActionSvc: &MockActionService{GetStatusActionPopulatedFunc: func(_ context.Context, _ string, _ map[string]string) (*config.PopulatedAction, error) {
			return &config.PopulatedAction{Action: config.ActionAdvanceStatus}, nil
		}},
		WorkflowSvc: defaultWorkflowSvc(),
		Dispatchers: map[string]AgentDispatcher{"": &MockDispatcher{}},
	})
	require.NoError(t, err)

	loop := &runLoop{
		key:  "B001",
		opts: RunOptions{EntityType: "bug", CandidatePathsFile: "/tmp/paths.json", ReviewUnitsFile: "/tmp/units.json"},
	}
	ok := ctrl.advanceLoop(context.Background(), loop, stageOutcome{nextStatus: "qa"})
	require.True(t, ok)
	require.Empty(t, loop.opts.CandidatePathsFile)
	require.Empty(t, loop.opts.ReviewUnitsFile)
}

func TestExplicitCaptureManifestReadersEnforceBoundedRegularFilesAndNonEmptyUnits(t *testing.T) {
	skillDir, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	dir := t.TempDir()
	runDir := t.TempDir()

	realUnits := filepath.Join(dir, "real-units.json")
	require.NoError(t, os.WriteFile(realUnits, []byte(`{"a":[]}`), 0o600))
	symUnits := filepath.Join(dir, "sym-units.json")
	require.NoError(t, os.Symlink(realUnits, symUnits))
	err = ValidateExplicitCapturePrerequisites(context.Background(), skillDir, "", symUnits)
	require.Error(t, err)
	_, err = parentCaptureUnits(symUnits, runDir)
	require.Error(t, err)

	oversized := filepath.Join(dir, "big.json")
	big := append([]byte(`{"a":[`+"\"a.go\""), bytes.Repeat([]byte(" "), maxCaptureManifestBytes)...)
	require.NoError(t, os.WriteFile(oversized, append(big, []byte("]}")...), 0o600))
	err = ValidateExplicitCapturePrerequisites(context.Background(), skillDir, "", oversized)
	require.Error(t, err)
	require.True(t, errors.Is(err, gaterun.ErrSizeLimitExceeded))
	_, err = parentCaptureUnits(oversized, runDir)
	require.Error(t, err)
	require.True(t, errors.Is(err, gaterun.ErrSizeLimitExceeded))

	blankUnits := filepath.Join(dir, "blank-units.json")
	require.NoError(t, os.WriteFile(blankUnits, []byte(" \n "), 0o600))
	err = ValidateExplicitCapturePrerequisites(context.Background(), skillDir, "", blankUnits)
	require.ErrorContains(t, err, "invalid parent review unit manifest")
	_, err = parentCaptureUnits(blankUnits, runDir)
	require.ErrorContains(t, err, "invalid parent review unit manifest")
}
