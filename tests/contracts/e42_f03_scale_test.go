package contracts

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestTC006HistoricalSizeCapturedReviewCarriesUnaffectedPaths(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, link string
		want       tc006PreviewCounts
	}{
		{"linked", "['F-1']", tc006PreviewCounts{Carried: 408, Fresh: 4, Reopened: 1, ChangedReason: "path is outside the manifest or changed since the predecessor"}},
		// With no validated predecessor, the fixture's forced setup step is the
		// reported cause; TC-003 asserts the unknown-scope reason.
		{"unlinked", "[]", tc006PreviewCounts{Fresh: 412, Reopened: 409, ChangedReason: "forced transition in review history"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc006Replay(t, tc.link, tc.want)
		})
	}
}

// tc006Project commits the historical-size tree and returns its path selection.
func tc006Project(t *testing.T) (*bugPlanApprovalFixture, []string, string) {
	t.Helper()
	f := prepareTC001CompleteReview(t)
	paths := []string{"candidate.go", "impact.go", "companion.go"}
	for i := 0; i < 408; i++ {
		paths = append(paths, fmt.Sprintf("unaffected-%03d.go", i))
	}
	for _, path := range paths[1:] {
		require.NoError(t, os.WriteFile(filepath.Join(f.project, path), []byte("package p\n"), 0600))
	}
	commitCC044Files(t, f.project, paths[1:]...)
	tc004PauseWorkflow(t, f)
	f.shark("release", "B001", "--session", "fixture-session")
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// round 42\n"), 0600))
	selection := filepath.Join(t.TempDir(), "paths.json")
	data, err := json.Marshal(paths)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(selection, data, 0600))
	return f, paths, selection
}

func tc006Replay(t *testing.T, link string, want tc006PreviewCounts) {
	t.Helper()
	f, paths, selection := tc006Project(t)
	tools := tc006ReviewerTools(t, link)
	skill, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	firstResult := filepath.Join(t.TempDir(), "first.json")
	tc004RunProvider(t, f, tools, skill, selection, "", firstResult, "fail", "")
	firstDir, first := tc004FindCapture(t, f.project)
	tc006AssertPreviewCleaned(t, firstDir)
	t.Cleanup(func() { tc004RemoveSnapshot(f.project, first.CandidateRoot) })
	coverage, exists, err := gaterun.ReadReviewCoverage(firstDir)
	require.NoError(t, err)
	require.True(t, exists)
	tc006AssertLinkedGateFinding(t, firstResult, link)
	f.shark("claim", "B001", "--session", "scale-dev", "--by", "test")
	f.write("pass")
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "scale-dev", "--session", "scale-dev")
	f.shark("release", "B001", "--session", "scale-dev")
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// round 43 split\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "companion.go"), []byte("package p\n// new split\n"), 0600))
	units := tc006UnitManifest(t, append([]string{"candidate.go"}, paths[3:]...), first, coverage)
	preview := filepath.Join(t.TempDir(), "preview.json")
	result := filepath.Join(t.TempDir(), "result.json")
	tc004RunProvider(t, f, tools, skill, selection, units, result, "pass", preview)
	secondDir, second := tc004FindCapture(t, f.project, first.RunID)
	tc006AssertPreviewCleaned(t, secondDir)
	t.Cleanup(func() { tc004RemoveSnapshot(f.project, second.CandidateRoot) })
	// The reduced-assignment check applies only when something carries.
	if want.Carried > 0 {
		tc006AssertReviewerProcesses(t, f.project, firstDir, secondDir, first, second)
	}
	tc006AssertPreview(t, preview, paths, want)
	f.shark("claim", "B001", "--session", "scale-qa", "--by", "test")
	qa := exec.Command(f.binary, "run", "B001", "--apply-result", result, "--run-id", "scale-qa", "--session", "scale-qa", "--workdir", second.CandidateRoot, "--db", f.dbPath, "--json")
	qa.Dir = f.project
	output, err := qa.CombinedOutput()
	require.NoError(t, err, string(output))
}

func tc006AssertLinkedGateFinding(t *testing.T, path, link string) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var envelope struct {
		GateResult struct {
			Findings []struct {
				ReviewFindingIDs []string `json:"review_finding_ids"`
			} `json:"findings"`
		} `json:"gate_result"`
	}
	require.NoError(t, json.Unmarshal(data, &envelope))
	require.Len(t, envelope.GateResult.Findings, 1)
	ids := envelope.GateResult.Findings[0].ReviewFindingIDs
	require.Equal(t, link == "['F-1']", len(ids) == 1, "linked fixture must name the packet decision")
}

func tc006ReviewerTools(t *testing.T, link string) string {
	t.Helper()
	tools := t.TempDir()
	finding := ""
	if link != "[]" {
		finding = ",'review_finding_ids':" + link
	}
	provider := strings.Replace(tc003GateFindingProvider(t, false, finding), "encode=lambda value", tc006InvokeNativeWorkflow+"\nencode=lambda value", 1)
	require.NoError(t, os.WriteFile(filepath.Join(tools, "codex"), []byte(provider), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(tools, "native-review.js"), []byte(tc006NativeWorkflow), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(tools, "angle-reviewer.js"), []byte(tc006AngleReviewer), 0600))
	return tools
}

func tc006UnitManifest(t *testing.T, paths []string, first *gaterun.CaptureReceipt, coverage *gaterun.ReviewCoverage) string {
	t.Helper()
	declarations := map[string][]map[string]any{}
	for _, angle := range []string{"a", "b", "c", "d", "e", "f"} {
		for _, path := range paths {
			declarations[angle] = append(declarations[angle], map[string]any{"version": 2, "path": path, "obligation": "file_local", "inputs": []string{}, "dynamic_lookup": false, "predecessor_commit": first.CandidateCommit, "predecessor_run_id": first.RunID, "predecessor_operation_digest": coverage.OperationDigest})
		}
	}
	data, err := json.Marshal(declarations)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "units.json")
	require.NoError(t, os.WriteFile(path, data, 0600))
	return path
}

type tc006PreviewCounts struct {
	Carried, Fresh, Reopened int
	ChangedReason            string
}

func tc006AssertPreview(t *testing.T, path string, paths []string, want tc006PreviewCounts) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var preview struct {
		CarriedCount  int `json:"carried_count"`
		FreshCount    int `json:"fresh_count"`
		ReopenedCount int `json:"reopened_count"`
		Units         []struct {
			Path        string `json:"path"`
			Angle       string `json:"angle"`
			Disposition string `json:"disposition"`
			Reason      string `json:"reason"`
		} `json:"units"`
	}
	require.NoError(t, json.Unmarshal(data, &preview))
	require.Equal(t, want.Carried, preview.CarriedCount)
	require.Equal(t, want.Fresh, preview.FreshCount)
	require.Equal(t, want.Reopened, preview.ReopenedCount)
	require.Len(t, preview.Units, (len(paths)+1)*6)
	changedAngles := map[string]bool{}
	for _, unit := range preview.Units {
		if unit.Path == "candidate.go" {
			require.Equal(t, want.ChangedReason, unit.Reason)
			changedAngles[unit.Angle] = true
		}
		if unit.Path == "candidate.go" || unit.Path == "impact.go" || unit.Path == "companion.go" || unit.Path == "docs/plan/bugs/B001.repair-plan.md" {
			require.Equal(t, "fresh", unit.Disposition)
		} else if want.Carried > 0 {
			require.Equal(t, "carried", unit.Disposition)
		} else {
			require.Equal(t, "fresh", unit.Disposition)
			require.Equal(t, want.ChangedReason, unit.Reason)
		}
	}
	require.Equal(t, map[string]bool{"a": true, "b": true, "c": true, "d": true, "e": true, "f": true}, changedAngles)
}

func tc006AssertPreviewCleaned(t *testing.T, dir string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "review-preview-*.json"))
	require.NoError(t, err)
	require.Empty(t, files)
}

func TestCapturedPreviewRemovedAfterProviderFailure(t *testing.T) {
	t.Parallel()
	f := prepareTC001CompleteReview(t)
	tc004PauseWorkflow(t, f)
	f.shark("release", "B001", "--session", "fixture-session")
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// frozen\n"), 0600))
	tools := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tools, "codex"), []byte("#!/bin/sh\nexit 2\n"), 0700))
	selection := filepath.Join(t.TempDir(), "paths.json")
	require.NoError(t, os.WriteFile(selection, []byte(`["candidate.go"]`), 0600))
	skill, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	cmd := exec.Command(f.binary, "run", "B001", "--harness", "codex", "--candidate-paths-file", selection, "--db", f.dbPath, "--json")
	cmd.Dir = f.project
	cmd.Env = append(os.Environ(), "PATH="+tools+string(os.PathListSeparator)+os.Getenv("PATH"), "DEEP_REVIEW_SKILL_DIR="+skill)
	output, _ := cmd.CombinedOutput()
	require.Contains(t, string(output), `"outcome": "failed"`)
	dir, receipt := tc004FindCapture(t, f.project)
	t.Cleanup(func() { tc004RemoveSnapshot(f.project, receipt.CandidateRoot) })
	tc006AssertPreviewCleaned(t, dir)
}
