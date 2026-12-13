package commands

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func parseLocalRunModeFlags(t *testing.T, args []string) (*cobra.Command, runFlagState) {
	t.Helper()
	var st runFlagState
	cmd := &cobra.Command{Use: "run"}
	bindRunModeFlags(cmd, &st)
	require.NoError(t, cmd.ParseFlags(args))
	return cmd, st
}

func TestValidateRunModeState_RejectsInvalidCombinations(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		errIn string
	}{
		{"empty candidate-paths-file", []string{"--candidate-paths-file=  "}, "requires a nonempty value"},
		{"empty review-units-file", []string{"--review-units-file="}, "requires a nonempty value"},
		{"candidate-paths-file with dry-run", []string{"--candidate-paths-file=paths.json", "--dry-run"}, "cannot be combined"},
		{"review-units-file with dry-run", []string{"--review-units-file=units.json", "--dry-run"}, "cannot be combined"},
		{"review-units-file with review-preview", []string{"--review-units-file=units.json", "--review-preview=run-1"}, "cannot be combined"},
		{"candidate-paths-file with resume-run", []string{"--candidate-paths-file=paths.json", "--resume-run=run-1", "--session=s1"}, "cannot be combined"},
		{"review-units-file with apply-result", []string{"--review-units-file=units.json", "--apply-result=res.json", "--run-id=r1", "--session=s1"}, "cannot be combined"},
		{"dry-run with apply-result", []string{"--dry-run", "--apply-result=res.json", "--run-id=r1", "--session=s1"}, "--dry-run cannot be combined"},
		{"dry-run with resume-run", []string{"--dry-run", "--resume-run=run-1", "--session=s1"}, "--dry-run cannot be combined"},
		{"dry-run with validate-result", []string{"--dry-run", "--validate-result=res.json", "--session=s1"}, "--dry-run cannot be combined"},
		{"dry-run with review-preview", []string{"--dry-run", "--review-preview=run-1"}, "--dry-run cannot be combined"},
		{"dry-run with tracker-ledger-env", []string{"--dry-run", "--tracker-ledger-env", "--run-id=r1"}, "--dry-run cannot be combined"},
		{"false tracker-ledger-env with run-id", []string{"--tracker-ledger-env=false", "--run-id=r1"}, "--run-id requires"},
		{"parent-triage-observation empty", []string{"--apply-result=res.json", "--run-id=r1", "--session=s1", "--parent-triage-observation= "}, "requires a nonempty value"},
		{"parent-triage-observation without apply-result", []string{"--parent-triage-observation=obs.json"}, "--apply-result"},
		{"run-id empty", []string{"--apply-result=res.json", "--run-id= ", "--session=s1"}, "requires a nonempty value"},
		{"run-id without apply-result or ledger", []string{"--run-id=r1"}, "--apply-result"},
		{"session empty", []string{"--resume-run=r1", "--session="}, "requires a nonempty value"},
		{"session without special consumer", []string{"--session=s1"}, "--apply-result"},
		{"worktree with review-preview", []string{"--review-preview=r1", "--worktree"}, "--worktree"},
		{"worktree with resume-run", []string{"--resume-run=r1", "--session=s1", "--worktree"}, "--worktree"},
		{"worktree with apply-result", []string{"--apply-result=res.json", "--run-id=r1", "--session=s1", "--worktree"}, "--worktree"},
		{"worktree with tracker-ledger-env", []string{"--tracker-ledger-env", "--run-id=r1", "--worktree"}, "--worktree"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd, st := parseLocalRunModeFlags(t, tc.args)
			err := validateRunModeState(cmd, st)
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.errIn)
		})
	}
}

func TestValidateRunModeState_AllowsValidCombinations(t *testing.T) {
	validCases := []struct {
		name string
		args []string
	}{
		{"plain run", nil},
		{"apply-result with run-id session obs", []string{"--apply-result=res.json", "--run-id=r1", "--session=s1", "--parent-triage-observation=obs.json"}},
		{"apply-result with explicit false worktree and dry-run", []string{"--apply-result=res.json", "--run-id=r1", "--session=s1", "--worktree=false", "--dry-run=false"}},
		{"tracker-ledger-env with run-id", []string{"--tracker-ledger-env", "--run-id=r1"}},
		{"resume-run with session", []string{"--resume-run=r1", "--session=s1"}},
		{"validate-result with session", []string{"--validate-result=res.json", "--session=s1"}},
		{"review-units-file with false dry-run", []string{"--review-units-file=units.json", "--dry-run=false"}},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			cmd, st := parseLocalRunModeFlags(t, tc.args)
			require.NoError(t, validateRunModeState(cmd, st))
		})
	}
}

func TestValidateExplicitCaptureState(t *testing.T) {
	dir := t.TempDir()
	unitsPath := filepath.Join(dir, "units.json")
	require.NoError(t, os.WriteFile(unitsPath, []byte(`{"a":[]}`), 0o600))
	pathsPath := filepath.Join(dir, "paths.json")
	require.NoError(t, os.WriteFile(pathsPath, []byte(`["candidate.go"]`), 0o600))

	skillDir, err := filepath.Abs("../../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)

	t.Setenv("DEEP_REVIEW_SKILL_DIR", skillDir)
	err = validateExplicitCaptureState(context.Background(), "feature", "", unitsPath)
	require.Error(t, err)
	require.Contains(t, err.Error(), "bug")

	t.Setenv("DEEP_REVIEW_SKILL_DIR", "")
	err = validateExplicitCaptureState(context.Background(), "bug", "", unitsPath)
	require.Error(t, err)
	require.Contains(t, err.Error(), "DEEP_REVIEW_SKILL_DIR")

	t.Setenv("DEEP_REVIEW_SKILL_DIR", skillDir)
	badUnits := filepath.Join(dir, "bad-units.json")
	require.NoError(t, os.WriteFile(badUnits, []byte(`{not json`), 0o600))
	require.Error(t, validateExplicitCaptureState(context.Background(), "bug", "", badUnits))

	badPaths := filepath.Join(dir, "bad-paths.json")
	require.NoError(t, os.WriteFile(badPaths, []byte(`[]`), 0o600))
	require.Error(t, validateExplicitCaptureState(context.Background(), "bug", badPaths, unitsPath))

	require.NoError(t, validateExplicitCaptureState(context.Background(), "bug", pathsPath, unitsPath))
}
