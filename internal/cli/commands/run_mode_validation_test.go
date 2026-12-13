package commands

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"
)

func saveAndResetRunModeFlags(t *testing.T) {
	t.Helper()
	oldDryRun := runDryRun
	oldWorktree := runWorktree
	oldReviewPreview := runReviewPreviewID
	oldResume := runResumeID
	oldValidate := runValidateResultPath
	oldApply := runApplyResultPath
	oldApplyRunID := runApplyRunID
	oldTriageObs := runParentTriageObservationPath
	oldLedger := runTrackerLedgerEnv
	oldSession := runSession
	oldPaths := runCandidatePathsFile
	oldUnits := runReviewUnitsFile

	reset := func() {
		runDryRun = false
		runWorktree = false
		runReviewPreviewID = ""
		runResumeID = ""
		runValidateResultPath = ""
		runApplyResultPath = ""
		runApplyRunID = ""
		runParentTriageObservationPath = ""
		runTrackerLedgerEnv = false
		runSession = ""
		runCandidatePathsFile = ""
		runReviewUnitsFile = ""
		runCmd.Flags().VisitAll(func(f *pflag.Flag) {
			_ = f.Value.Set(f.DefValue)
			f.Changed = false
		})
	}
	reset()
	t.Cleanup(func() {
		reset()
		runDryRun = oldDryRun
		runWorktree = oldWorktree
		runReviewPreviewID = oldReviewPreview
		runResumeID = oldResume
		runValidateResultPath = oldValidate
		runApplyResultPath = oldApply
		runApplyRunID = oldApplyRunID
		runParentTriageObservationPath = oldTriageObs
		runTrackerLedgerEnv = oldLedger
		runSession = oldSession
		runCandidatePathsFile = oldPaths
		runReviewUnitsFile = oldUnits
	})
}

func newTestRunCmd(t *testing.T, flagSets map[string]string) *cobra.Command {
	t.Helper()
	saveAndResetRunModeFlags(t)
	for name, val := range flagSets {
		require.NoError(t, runCmd.Flags().Set(name, val))
	}
	return runCmd
}

func TestValidateRunModes_RejectsInvalidCaptureAndCompanionCombinations(t *testing.T) {
	cases := []struct {
		name  string
		flags map[string]string
		errIn string
	}{
		{"empty candidate-paths-file", map[string]string{"candidate-paths-file": "  "}, "requires a nonempty value"},
		{"empty review-units-file", map[string]string{"review-units-file": ""}, "requires a nonempty value"},
		{"candidate-paths-file with dry-run", map[string]string{"candidate-paths-file": "paths.json", "dry-run": "true"}, "cannot be combined"},
		{"review-units-file with dry-run", map[string]string{"review-units-file": "units.json", "dry-run": "true"}, "cannot be combined"},
		{"review-units-file with review-preview", map[string]string{"review-units-file": "units.json", "review-preview": "run-1"}, "cannot be combined"},
		{"candidate-paths-file with resume-run", map[string]string{"candidate-paths-file": "paths.json", "resume-run": "run-1", "session": "s1"}, "cannot be combined"},
		{"review-units-file with apply-result", map[string]string{"review-units-file": "units.json", "apply-result": "res.json", "run-id": "r1", "session": "s1"}, "cannot be combined"},
		{"parent-triage-observation empty", map[string]string{"apply-result": "res.json", "run-id": "r1", "session": "s1", "parent-triage-observation": " "}, "requires a nonempty value"},
		{"parent-triage-observation without apply-result", map[string]string{"parent-triage-observation": "obs.json"}, "--apply-result"},
		{"run-id empty", map[string]string{"apply-result": "res.json", "run-id": " ", "session": "s1"}, "requires a nonempty value"},
		{"run-id without apply-result or ledger", map[string]string{"run-id": "r1"}, "--apply-result"},
		{"session empty", map[string]string{"resume-run": "r1", "session": ""}, "requires a nonempty value"},
		{"session without special consumer", map[string]string{"session": "s1"}, "--apply-result"},
		{"worktree with review-preview", map[string]string{"review-preview": "r1", "worktree": "true"}, "--worktree"},
		{"worktree with resume-run", map[string]string{"resume-run": "r1", "session": "s1", "worktree": "true"}, "--worktree"},
		{"worktree with apply-result", map[string]string{"apply-result": "res.json", "run-id": "r1", "session": "s1", "worktree": "true"}, "--worktree"},
		{"worktree with tracker-ledger-env", map[string]string{"tracker-ledger-env": "true", "run-id": "r1", "worktree": "true"}, "--worktree"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newTestRunCmd(t, tc.flags)
			err := validateRunModes(cmd)
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.errIn)
		})
	}
}

func TestValidateRunModes_AllowsValidCompanionCombinations(t *testing.T) {
	validCases := []struct {
		name  string
		flags map[string]string
	}{
		{"plain run", map[string]string{}},
		{"apply-result with run-id session obs", map[string]string{"apply-result": "res.json", "run-id": "r1", "session": "s1", "parent-triage-observation": "obs.json"}},
		{"tracker-ledger-env with run-id", map[string]string{"tracker-ledger-env": "true", "run-id": "r1"}},
		{"resume-run with session", map[string]string{"resume-run": "r1", "session": "s1"}},
		{"validate-result with session", map[string]string{"validate-result": "res.json", "session": "s1"}},
		{"review-units-file on live dispatch", map[string]string{"review-units-file": "units.json"}},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newTestRunCmd(t, tc.flags)
			require.NoError(t, validateRunModes(cmd))
		})
	}
}

func TestValidateExplicitCaptureCLI(t *testing.T) {
	saveAndResetRunModeFlags(t)

	unitsPath := filepath.Join(t.TempDir(), "units.json")
	require.NoError(t, os.WriteFile(unitsPath, []byte(`{"a":[]}`), 0o600))
	pathsPath := filepath.Join(t.TempDir(), "paths.json")
	require.NoError(t, os.WriteFile(pathsPath, []byte(`["candidate.go"]`), 0o600))

	skillDir, err := filepath.Abs("../../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)

	// Non-bug entity must be rejected when capture flags are set.
	runReviewUnitsFile = unitsPath
	t.Setenv("DEEP_REVIEW_SKILL_DIR", skillDir)
	err = validateExplicitCaptureCLI(context.Background(), "feature")
	require.Error(t, err)
	require.Contains(t, err.Error(), "bug")

	// Missing DEEP_REVIEW_SKILL_DIR must be rejected for bug entity.
	t.Setenv("DEEP_REVIEW_SKILL_DIR", "")
	err = validateExplicitCaptureCLI(context.Background(), "bug")
	require.Error(t, err)
	require.Contains(t, err.Error(), "DEEP_REVIEW_SKILL_DIR")

	// Malformed units file must be rejected even when DEEP_REVIEW_SKILL_DIR is set.
	t.Setenv("DEEP_REVIEW_SKILL_DIR", skillDir)
	badUnits := filepath.Join(t.TempDir(), "bad-units.json")
	require.NoError(t, os.WriteFile(badUnits, []byte(`{not json`), 0o600))
	runReviewUnitsFile = badUnits
	err = validateExplicitCaptureCLI(context.Background(), "bug")
	require.Error(t, err)

	// Malformed candidate-paths-file must be rejected.
	badPaths := filepath.Join(t.TempDir(), "bad-paths.json")
	require.NoError(t, os.WriteFile(badPaths, []byte(`[]`), 0o600))
	runReviewUnitsFile = unitsPath
	runCandidatePathsFile = badPaths
	err = validateExplicitCaptureCLI(context.Background(), "bug")
	require.Error(t, err)

	// Valid bug + DEEP_REVIEW_SKILL_DIR + valid paths & units passes.
	runCandidatePathsFile = pathsPath
	require.NoError(t, validateExplicitCaptureCLI(context.Background(), "bug"))
}
