package contracts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func setupUnitsOnlyDispatchFixture(t *testing.T) (*bugPlanApprovalFixture, string, string, string, string) {
	t.Helper()
	f := prepareTC001CompleteReview(t)
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "other.go"), []byte("package p\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "impact.go"), []byte("package p\n"), 0o600))
	commitCC044Files(t, f.project, "other.go", "impact.go")
	tc004PauseWorkflow(t, f)
	f.shark("release", "B001", "--session", "fixture-session")
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// round 42\n"), 0o600))

	tools := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tools, "codex"), []byte(tc004Provider), 0o700))
	paths := filepath.Join(t.TempDir(), "paths.json")
	require.NoError(t, os.WriteFile(paths, []byte(`["candidate.go","other.go","impact.go"]`), 0o600))
	skill, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)

	firstResult := filepath.Join(t.TempDir(), "first.json")
	tc004RunProvider(t, f, tools, skill, paths, "", firstResult, "fail", filepath.Join(t.TempDir(), "first-preview.json"))
	firstDir, first := tc004FindCapture(t, f.project, "")
	firstCoverage, exists, err := gaterun.ReadReviewCoverage(firstDir)
	require.NoError(t, err)
	require.True(t, exists)
	t.Cleanup(func() { tc004RemoveSnapshot(f.project, first.CandidateRoot) })

	f.shark("claim", "B001", "--session", "dev-session", "--by", "test")
	f.write("pass")
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "tc004-dev", "--session", "dev-session")
	f.shark("release", "B001", "--session", "dev-session")

	require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// round 43\n"), 0o600))
	commitCC044Files(t, f.project, "candidate.go")
	return f, tools, skill, tc004SiblingManifest(t, first, firstCoverage), first.RunID
}

func runUnitsCLI(f *bugPlanApprovalFixture, tools, skill string, extraEnv []string, extraArgs ...string) (string, error) {
	args := append([]string{"run", "B001", "--harness", "codex"}, extraArgs...)
	args = append(args, "--db", f.dbPath, "--json")
	cmd := exec.Command(f.binary, args...)
	cmd.Dir = f.project
	var env []string
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "DEEP_REVIEW_SKILL_DIR=") || strings.HasPrefix(entry, "PATH=") {
			continue
		}
		env = append(env, entry)
	}
	env = append(env, "PATH="+tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	if skill != "" {
		env = append(env, "DEEP_REVIEW_SKILL_DIR="+skill)
	}
	cmd.Env = append(env, extraEnv...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func newSentinelCodex(t *testing.T) (string, string) {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "launched.txt")
	tools := t.TempDir()
	script := "#!/bin/sh\necho launched > \"" + marker + "\"\nexit 1\n"
	require.NoError(t, os.WriteFile(filepath.Join(tools, "codex"), []byte(script), 0o700))
	return tools, marker
}

func TestE42F03_UnitsOnlyRequiresCaptureAndCarriesWithoutSkillEnvBypass(t *testing.T) {
	t.Parallel()
	f, tools, skill, unitFile, firstRunID := setupUnitsOnlyDispatchFixture(t)
	sentinelTools, marker := newSentinelCodex(t)

	out, err := runUnitsCLI(f, sentinelTools, "", nil, "--review-units-file", unitFile)
	require.Error(t, err, out)
	_, statErr := os.Stat(marker)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	pathsFile := filepath.Join(t.TempDir(), "paths.json")
	require.NoError(t, os.WriteFile(pathsFile, []byte(`["candidate.go"]`), 0o600))
	out, err = runUnitsCLI(f, sentinelTools, "", nil, "--candidate-paths-file", pathsFile)
	require.Error(t, err, out)
	_, statErr = os.Stat(marker)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	badUnits := filepath.Join(t.TempDir(), "bad-units.json")
	require.NoError(t, os.WriteFile(badUnits, []byte(`{"z":[]}`), 0o600))
	out, err = runUnitsCLI(f, sentinelTools, skill, nil, "--review-units-file", badUnits)
	require.Error(t, err, out)
	_, statErr = os.Stat(marker)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	secondResult := filepath.Join(t.TempDir(), "second.json")
	previewPath := filepath.Join(t.TempDir(), "preview.json")
	out, err = runUnitsCLI(f, tools, skill,
		[]string{"TC004_SOURCE=" + f.project, "TC004_RESULT=" + secondResult, "TC004_OUTCOME=pass", "TC004_DRIFT=no", "TC004_PREVIEW=" + previewPath},
		"--review-units-file", unitFile,
	)
	require.NoError(t, err, out)
	secondDir, second := tc004FindCapture(t, f.project, firstRunID)
	t.Cleanup(func() { tc004RemoveSnapshot(f.project, second.CandidateRoot) })
	require.NotEqual(t, f.project, second.CandidateRoot)
	tc004AssertSiblingPreview(t, previewPath)
	coverage, exists, err := gaterun.ReadReviewCoverage(secondDir)
	require.NoError(t, err)
	require.True(t, exists)
	require.NotEmpty(t, coverage.CaptureDigest)

	f.shark("claim", "B001", "--session", "qa-sibling", "--by", "test")
	tc004ApplyQA(t, f, secondResult, second.CandidateRoot)
}

func TestE42F03_CaptureFlagsRejectedOffCodeReviewAndNoOptionControlStillLaunches(t *testing.T) {
	t.Parallel()
	f := prepareTC001CompleteReview(t)
	f.shark("release", "B001", "--session", "fixture-session")
	tc004PauseWorkflow(t, f)

	f.shark("status", "set", "B001", "development", "--force", "--reason", "test off-code_review capture rejection")
	unitsFile := filepath.Join(t.TempDir(), "units.json")
	require.NoError(t, os.WriteFile(unitsFile, []byte(`{"a":[]}`), 0o600))
	skill, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)

	sentinelTools, marker := newSentinelCodex(t)
	out, err := runUnitsCLI(f, sentinelTools, skill, nil, "--review-units-file", unitsFile)
	require.Error(t, err, out)
	_, statErr := os.Stat(marker)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	f.shark("status", "set", "B001", "code_review", "--force", "--reason", "test no-option native control")
	out, _ = runUnitsCLI(f, sentinelTools, "", nil)
	_, statErr = os.Stat(marker)
	require.NoError(t, statErr, "no-option native bug dispatch must launch without DEEP_REVIEW_SKILL_DIR: %s", out)
}

func TestE42F03_DryRunAndFalseBooleansRejectedBeforeMutationOrLaunch(t *testing.T) {
	t.Parallel()
	f := prepareTC001CompleteReview(t)
	f.shark("status", "set", "B001", "development", "--force", "--reason", "setup development for dry-run and apply-result")
	f.write("pass")
	sentinelTools, marker := newSentinelCodex(t)

	for _, args := range [][]string{
		{"--dry-run", "--apply-result", f.resultPath, "--run-id", "dry-apply", "--session", "fixture-session"},
		{"--dry-run", "--resume-run", "dry-resume", "--session", "fixture-session"},
		{"--dry-run", "--tracker-ledger-env", "--run-id", "dry-ledger"},
	} {
		out, err := runUnitsCLI(f, sentinelTools, "", nil, args...)
		require.Error(t, err, out)
		require.Contains(t, out, "--dry-run cannot be combined")
	}
	_, dirErr := os.Stat(filepath.Join(f.project, ".shark", "runs", "dry-apply"))
	require.ErrorIs(t, dirErr, os.ErrNotExist)
	_, dirErr = os.Stat(filepath.Join(f.project, ".shark", "runs", "dry-ledger"))
	require.ErrorIs(t, dirErr, os.ErrNotExist)
	require.Contains(t, string(f.shark("bug", "get", "B001")), `"status": "development"`)

	out, err := runUnitsCLI(f, sentinelTools, "", nil, "--tracker-ledger-env=false", "--run-id", "orphan-id")
	require.Error(t, err, out)
	require.Contains(t, out, "--run-id requires")
	_, statErr := os.Stat(marker)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	out, err = runUnitsCLI(f, sentinelTools, "", nil, "--worktree=false", "--apply-result", f.resultPath, "--run-id", "false-wt-apply", "--session", "fixture-session")
	require.NoError(t, err, out)
}

func TestE42F03_BugWorkflowRoutePreflightRunsBeforeSpecialModes(t *testing.T) {
	t.Parallel()
	f := prepareTC001CompleteReview(t)
	f.shark("status", "set", "B001", "development", "--force", "--reason", "setup development for validate-result control")
	f.write("pass")
	sentinelTools, _ := newSentinelCodex(t)

	out, err := runUnitsCLI(f, sentinelTools, "", nil, "--validate-result", f.resultPath, "--session", "fixture-session")
	require.NoError(t, err, out)
	require.Contains(t, out, `"result": "valid"`)

	// Break later code_review route in project bug.yaml so ValidateBugEvidenceRoutes fails.
	bugYAML := filepath.Join(f.project, "shark-data", "workflow", "bug.yaml")
	raw, err := os.ReadFile(bugYAML)
	require.NoError(t, err)
	broken := strings.Replace(string(raw), "      pass: qa", "      pass: development", 1)
	require.NotEqual(t, string(raw), broken)
	require.NoError(t, os.WriteFile(bugYAML, []byte(broken), 0o600))

	for _, args := range [][]string{
		{"--validate-result", f.resultPath, "--session", "fixture-session"},
		{"--tracker-ledger-env", "--run-id", "bad-route-ledger"},
		{"--apply-result", f.resultPath, "--run-id", "bad-route-apply", "--session", "fixture-session"},
	} {
		out, err = runUnitsCLI(f, sentinelTools, "", nil, args...)
		require.Error(t, err, out)
		require.Contains(t, out, "invalid bug workflow")
	}
	_, dirErr := os.Stat(filepath.Join(f.project, ".shark", "runs", "bad-route-apply"))
	require.ErrorIs(t, dirErr, os.ErrNotExist)
}

func TestLegacyBugReviewDispatchWithoutStructuredPlan(t *testing.T) {
	t.Parallel()
	skillDir, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	for _, tc := range []struct {
		name, skill string
	}{
		{"no-skill", ""},
		{"inherited-skill", skillDir},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setupLegacyBugReviewFixture(t)
			tools, marker := newSentinelCodex(t)
			sentinel, err := os.ReadFile(filepath.Join(tools, "codex"))
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(tools, "claude"), sentinel, 0o700))
			out, _ := runUnitsCLI(f, tools, tc.skill, nil)
			require.FileExists(t, marker, "legacy native review never launched (%s): %s", tc.name, out)
		})
	}
	f := setupLegacyBugReviewFixture(t)
	tools, _ := newSentinelCodex(t)
	paths := filepath.Join(t.TempDir(), "paths.json")
	require.NoError(t, os.WriteFile(paths, []byte(`["candidate.go"]`), 0o600))
	out, err := runUnitsCLI(f, tools, skillDir, nil, "--candidate-paths-file", paths)
	require.Error(t, err, out)
	require.Contains(t, out, "explicit review capture requires bug workflow")
}

func setupLegacyBugReviewFixture(t *testing.T) *bugPlanApprovalFixture {
	t.Helper()
	f := prepareBugPlanApprovalFixture(t)
	f.shark("release", "B001", "--session", "fixture-session")
	path := filepath.Join(f.project, "shark-data", "workflow", "bug.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	lines := strings.Split(string(data), "\n")
	legacy := make([]string, 0, len(lines))
	roles := false
	for _, line := range lines {
		if line == "    outcome_roles:" {
			roles = true
			continue
		}
		if roles && strings.HasPrefix(line, "      ") {
			continue
		}
		roles = false
		legacy = append(legacy, strings.ReplaceAll(line, "result_contract: gate_result_v1", "result_contract: legacy"))
	}
	require.NoError(t, os.WriteFile(path, []byte(strings.Join(legacy, "\n")), 0o600))
	setTC001CodeReview(t, f)
	next := string(f.shark("next", "B001"))
	require.Contains(t, next, "code_review")
	require.Contains(t, next, `"result_contract": "legacy"`)
	return f
}
