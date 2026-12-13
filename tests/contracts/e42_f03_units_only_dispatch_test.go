package contracts

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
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
	firstPreview := filepath.Join(t.TempDir(), "first-preview.json")
	tc004RunProvider(t, f, tools, skill, paths, "", firstResult, "fail", firstPreview)
	firstDir, first := tc004FindCapture(t, f.project, "")
	firstCoverage, exists, err := gaterun.ReadReviewCoverage(firstDir)
	require.NoError(t, err)
	require.True(t, exists)
	t.Cleanup(func() { tc004RemoveSnapshot(f.project, first.CandidateRoot) })

	f.shark("claim", "B001", "--session", "dev-session", "--by", "test")
	f.write("pass")
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "tc004-dev", "--session", "dev-session")
	f.shark("release", "B001", "--session", "dev-session")

	// Clean committed successor on candidate.go so implicit capture manifest applies cleanly.
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// round 43\n"), 0o600))
	commitCC044Files(t, f.project, "candidate.go")

	unitFile := tc004SiblingManifest(t, first, firstCoverage)
	return f, tools, skill, unitFile, first.RunID
}

func runUnitsCLI(f *bugPlanApprovalFixture, tools, skill string, extraEnv []string, extraArgs ...string) (string, error) {
	args := append([]string{"run", "B001", "--harness", "codex"}, extraArgs...)
	args = append(args, "--db", f.dbPath, "--json")
	cmd := exec.Command(f.binary, args...)
	cmd.Dir = f.project
	env := []string{}
	for _, entry := range os.Environ() {
		if len(entry) >= 22 && entry[:22] == "DEEP_REVIEW_SKILL_DIR=" {
			continue
		}
		if len(entry) >= 5 && entry[:5] == "PATH=" {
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

func TestE42F03_UnitsOnlyRequiresCaptureAndCarriesWithoutSkillEnvBypass(t *testing.T) {
	t.Parallel()
	f, tools, skill, unitFile, firstRunID := setupUnitsOnlyDispatchFixture(t)

	marker := filepath.Join(t.TempDir(), "launched.txt")
	sentinelTools := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(sentinelTools, "codex"), []byte("#!/bin/sh\necho launched > \""+marker+"\"\nexit 1\n"), 0o700))

	// 1. --review-units-file WITHOUT DEEP_REVIEW_SKILL_DIR must fail before launching provider.
	out, err := runUnitsCLI(f, sentinelTools, "", nil, "--review-units-file", unitFile)
	require.Error(t, err, out)
	_, statErr := os.Stat(marker)
	require.ErrorIs(t, statErr, os.ErrNotExist, "provider must not launch when DEEP_REVIEW_SKILL_DIR is unset")

	// 2. --candidate-paths-file WITHOUT DEEP_REVIEW_SKILL_DIR must fail before launching provider.
	pathsFile := filepath.Join(t.TempDir(), "paths.json")
	require.NoError(t, os.WriteFile(pathsFile, []byte(`["candidate.go"]`), 0o600))
	out, err = runUnitsCLI(f, sentinelTools, "", nil, "--candidate-paths-file", pathsFile)
	require.Error(t, err, out)
	_, statErr = os.Stat(marker)
	require.ErrorIs(t, statErr, os.ErrNotExist, "provider must not launch when candidate-paths-file lacks skill dir")

	// 3. Malformed --review-units-file WITH DEEP_REVIEW_SKILL_DIR must fail before launching provider.
	badUnits := filepath.Join(t.TempDir(), "bad-units.json")
	require.NoError(t, os.WriteFile(badUnits, []byte(`{"z":[]}`), 0o600))
	out, err = runUnitsCLI(f, sentinelTools, skill, nil, "--review-units-file", badUnits)
	require.Error(t, err, out)
	_, statErr = os.Stat(marker)
	require.ErrorIs(t, statErr, os.ErrNotExist, "provider must not launch on malformed units manifest")

	// 4. --review-units-file WITH DEEP_REVIEW_SKILL_DIR (no --candidate-paths-file) must enter capture,
	// isolate working dir, emit scope+preview, and carry unaffected unit.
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
	var preview struct {
		CarriedCount int `json:"carried_count"`
	}
	previewBytes, err := os.ReadFile(previewPath)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(previewBytes, &preview))
	require.GreaterOrEqual(t, preview.CarriedCount, 1)
	_ = secondDir
}

func TestE42F03_CaptureFlagsRejectedOffCodeReviewAndNoOptionControlStillLaunches(t *testing.T) {
	t.Parallel()
	f := prepareTC001CompleteReview(t)
	f.shark("release", "B001", "--session", "fixture-session")
	tc004PauseWorkflow(t, f)

	// Move B001 out of code_review into development.
	f.shark("status", "set", "B001", "development", "--force", "--reason", "test off-code_review capture rejection")
	unitsFile := filepath.Join(t.TempDir(), "units.json")
	require.NoError(t, os.WriteFile(unitsFile, []byte(`{"a":[]}`), 0o600))
	skill, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)

	marker := filepath.Join(t.TempDir(), "launched.txt")
	sentinelTools := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(sentinelTools, "codex"), []byte("#!/bin/sh\necho launched > \""+marker+"\"\nexit 0\n"), 0o700))

	// Off-code_review stage with --review-units-file must fail before launch.
	out, err := runUnitsCLI(f, sentinelTools, skill, nil, "--review-units-file", unitsFile)
	require.Error(t, err, out)
	_, statErr := os.Stat(marker)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	// Return B001 to code_review with no capture flags & no skill env -> uncaptured native control launches normally.
	f.shark("status", "set", "B001", "code_review", "--force", "--reason", "test no-option native control")
	out, err = runUnitsCLI(f, sentinelTools, "", nil)
	_ = err
	_, statErr = os.Stat(marker)
	require.NoError(t, statErr, "no-option native bug dispatch must still launch provider without DEEP_REVIEW_SKILL_DIR: %s", out)
}
