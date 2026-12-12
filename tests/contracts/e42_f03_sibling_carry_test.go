package contracts

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func TestTC004SiblingSnapshotsCarryOnlyExplicitUnchangedUnit(t *testing.T) {
	t.Parallel()
	tc004SiblingSnapshots(t, "carry")
}

func TestTC004AmbiguousPredecessorCoverageCarriesNothing(t *testing.T) {
	t.Parallel()
	tc004SiblingSnapshots(t, "ambiguous")
}

func TestTC005MixedAngleCountsPathFreshOnce(t *testing.T) {
	t.Parallel()
	tc004SiblingSnapshots(t, "reopened")
}

func tc004SiblingSnapshots(t *testing.T, mode string) {
	f := prepareTC001CompleteReview(t)
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "other.go"), []byte("package p\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "impact.go"), []byte("package p\n"), 0600))
	commitCC044Files(t, f.project, "other.go", "impact.go")
	tc004PauseWorkflow(t, f)
	f.shark("release", "B001", "--session", "fixture-session")
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// round 42\n"), 0600))
	tools := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tools, "codex"), []byte(tc004Provider), 0700))
	paths := filepath.Join(t.TempDir(), "paths.json")
	require.NoError(t, os.WriteFile(paths, []byte(`["candidate.go","other.go","impact.go"]`), 0600))
	skill, err := filepath.Abs("../../skills/shark-rider/skills/deep-review")
	require.NoError(t, err)
	firstResult := filepath.Join(t.TempDir(), "first.json")
	firstPreview := tc005FirstPreview(t, mode)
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
	require.NoError(t, os.WriteFile(filepath.Join(f.project, "candidate.go"), []byte("package p\n// round 43\n"), 0600))
	unitFile := tc004SiblingManifest(t, first, firstCoverage)
	if mode == "reopened" {
		tc005ReopenAngleInput(t, unitFile)
	}
	tc005SelectDirectInspection(t, mode, tools)
	if tc004AssertAmbiguousSeedCarriesNothing(t, f, mode, tools, skill, paths, unitFile, firstDir) {
		return
	}
	result := filepath.Join(t.TempDir(), "second.json")
	previewPath := filepath.Join(t.TempDir(), "preview.json")
	tc004RunProvider(t, f, tools, skill, paths, unitFile, result, "pass", previewPath)
	secondDir, second := tc004FindCapture(t, f.project, first.RunID)
	t.Cleanup(func() { tc004RemoveSnapshot(f.project, second.CandidateRoot) })
	if mode == "reopened" {
		tc005AssertMixedPreview(t, previewPath)
	} else {
		tc004AssertSiblingPreview(t, previewPath)
	}
	f.shark("claim", "B001", "--session", "qa-sibling", "--by", "test")
	tc005AssertAppliedPacket(t, secondDir, second, mode)
	tc004CheckCapturedReceiptIntegrity(t, f, firstDir, secondDir, result, second.CandidateRoot, "qa-sibling")
	tc004ApplyQA(t, f, result, second.CandidateRoot)
}

func tc004ApplyQA(t *testing.T, f *bugPlanApprovalFixture, result, workdir string) {
	t.Helper()
	qa := exec.Command(f.binary, "run", "B001", "--apply-result", result, "--run-id", "tc004-qa", "--session", "qa-sibling", "--workdir", workdir, "--db", f.dbPath, "--json")
	qa.Dir = f.project
	out, err := qa.CombinedOutput()
	require.NoError(t, err, string(out))
}

// A predecessor record that two readers could read differently seeds no carry.
func tc004AssertAmbiguousSeedCarriesNothing(t *testing.T, f *bugPlanApprovalFixture, mode, tools, skill, paths, units, firstDir string) bool {
	t.Helper()
	if mode != "ambiguous" {
		return false
	}
	path := filepath.Join(firstDir, "review-coverage.json")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &fields))
	require.Contains(t, fields, "run_id")
	ambiguous := `{"RUN_ID":` + string(fields["run_id"]) + "," + strings.TrimPrefix(strings.TrimSpace(string(data)), "{")
	require.NoError(t, os.Chmod(path, 0600))
	require.NoError(t, os.WriteFile(path, []byte(ambiguous), 0600))
	preview := filepath.Join(t.TempDir(), "preview.json")
	tc004RunProvider(t, f, tools, skill, paths, units, filepath.Join(t.TempDir(), "second.json"), "pass", preview)
	_, second := tc004FindCapture(t, f.project, filepath.Base(firstDir))
	t.Cleanup(func() { tc004RemoveSnapshot(f.project, second.CandidateRoot) })
	out, err := os.ReadFile(preview)
	require.NoError(t, err)
	var got struct {
		CarriedCount int `json:"carried_count"`
	}
	require.NoError(t, json.Unmarshal(out, &got))
	require.Zero(t, got.CarriedCount)
	return true
}

func tc005FirstPreview(t *testing.T, mode string) string {
	t.Helper()
	if mode == "reopened" {
		return filepath.Join(t.TempDir(), "first-preview.json")
	}
	return ""
}

func tc005SelectDirectInspection(t *testing.T, mode, tools string) {
	t.Helper()
	if mode == "direct" {
		replacement := "angles['a']['reviewed_files'].append('other.go')\nangles['a']['carried_units']=[u for u in angles['a']['carried_units'] if u['path']!='other.go']\nangle,decision=encode(angles),encode(decisions)"
		provider := strings.Replace(tc004Provider, "angle,decision=encode(angles),encode(decisions)", replacement, 1)
		require.NoError(t, os.WriteFile(filepath.Join(tools, "codex"), []byte(provider), 0700))
	}
}

func tc004PauseWorkflow(t *testing.T, f *bugPlanApprovalFixture) {
	t.Helper()
	path := filepath.Join(f.project, "shark-data", "workflow", "bug.yaml")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	text := string(raw)
	for _, name := range []string{"code_review", "development", "qa"} {
		before, tail, ok := strings.Cut(text, "  "+name+":\n")
		require.True(t, ok)
		if name == "code_review" {
			tail = strings.Replace(tail, "    provider: anthropic", "    provider: codex", 1)
		} else {
			tail = strings.Replace(tail, "    action: spawn_agent", "    action: pause", 1)
		}
		text = before + "  " + name + ":\n" + tail
	}
	require.NoError(t, os.WriteFile(path, []byte(text), 0600))
}

func tc004RunProvider(t *testing.T, f *bugPlanApprovalFixture, tools, skill, paths, units, result, outcome, preview string) {
	t.Helper()
	args := []string{"run", "B001", "--harness", "codex", "--db", f.dbPath, "--json"}
	if paths != "" {
		args = append(args, "--candidate-paths-file", paths)
	}
	if units != "" {
		args = append(args, "--review-units-file", units)
	}
	cmd := exec.Command(f.binary, args...)
	cmd.Dir = f.project
	cmd.Env = append(os.Environ(), "PATH="+tools+string(os.PathListSeparator)+os.Getenv("PATH"), "DEEP_REVIEW_SKILL_DIR="+skill, "TC004_SOURCE="+f.project, "TC004_RESULT="+result, "TC004_OUTCOME="+outcome, "TC004_DRIFT=no", "TC004_PREVIEW="+preview, "TC004_FINDING="+map[bool]string{true: "yes", false: "no"}[outcome == "fail" && preview == ""])
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	if strings.Contains(string(out), `"outcome": "failed"`) {
		entries, _ := os.ReadDir(filepath.Join(f.project, ".shark", "runs"))
		for _, entry := range entries {
			dir := filepath.Join(f.project, ".shark", "runs", entry.Name())
			receipt, ok, _ := gaterun.ReadCaptureReceipt(dir)
			if !ok {
				continue
			}
			state, hasState, _ := gaterun.LoadOperationState(dir)
			if hasState && state.PersistenceState == gaterun.PersistenceStateTransitioned {
				continue
			}
			f.shark("claim", "B001", "--session", receipt.SessionID, "--by", "test")
			retry := exec.Command(f.binary, "run", "B001", "--apply-result", result, "--run-id", receipt.RunID, "--session", receipt.SessionID, "--workdir", receipt.CandidateRoot, "--db", f.dbPath, "--json")
			retry.Dir = f.project
			detail, _ := retry.CombinedOutput()
			t.Fatalf("run failed: %s\nretry: %s", out, detail)
		}
		t.Fatalf("run failed: %s", out)
	}
}

func tc004FindCapture(t *testing.T, root string, exclude ...string) (string, *gaterun.CaptureReceipt) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, ".shark", "runs"))
	require.NoError(t, err)
	for _, entry := range entries {
		dir := filepath.Join(root, ".shark", "runs", entry.Name())
		receipt, ok, err := gaterun.ReadCaptureReceipt(dir)
		if err == nil && ok && !tc004ContainsString(exclude, receipt.RunID) {
			return dir, receipt
		}
	}
	t.Fatal("capture not found")
	return "", nil
}
func tc004RemoveSnapshot(root, snapshot string) {
	_ = exec.Command("git", "-C", root, "worktree", "remove", "--force", snapshot).Run()
	_ = os.RemoveAll(filepath.Dir(snapshot))
}

func tc004ContainsString(items []string, value string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}

func tc004SiblingManifest(t *testing.T, first *gaterun.CaptureReceipt, firstCoverage *gaterun.ReviewCoverage) string {
	t.Helper()
	unit := map[string]any{"version": 2, "path": "other.go", "obligation": "file_local", "inputs": []string{}, "dynamic_lookup": false, "predecessor_commit": first.CandidateCommit, "predecessor_run_id": first.RunID, "predecessor_operation_digest": firstCoverage.OperationDigest}
	declarations := map[string]any{}
	for _, angle := range []string{"a", "b", "c", "d", "e", "f"} {
		affected := map[string]any{}
		for key, value := range unit {
			affected[key] = value
		}
		affected["path"], affected["inputs"] = "impact.go", []string{"candidate.go"}
		declarations[angle] = []any{unit, affected}
	}
	manifest, err := json.Marshal(declarations)
	require.NoError(t, err)
	unitFile := filepath.Join(t.TempDir(), "units.json")
	require.NoError(t, os.WriteFile(unitFile, manifest, 0600))
	return unitFile
}

func tc004AssertSiblingPreview(t *testing.T, previewPath string) {
	t.Helper()
	data, err := os.ReadFile(previewPath)
	require.NoError(t, err)
	var preview struct {
		CarriedCount int                         `json:"carried_count"`
		CarryUnits   map[string][]map[string]any `json:"carry_units"`
		Units        []struct {
			Path        string `json:"path"`
			Disposition string `json:"disposition"`
			Reason      string `json:"reason"`
		} `json:"units"`
	}
	require.NoError(t, json.Unmarshal(data, &preview))
	require.Equal(t, 1, preview.CarriedCount)
	for _, item := range preview.Units {
		require.Contains(t, []string{"fresh", "carried"}, item.Disposition)
		if item.Path == "impact.go" || item.Path == "candidate.go" {
			require.Equal(t, "fresh", item.Disposition)
			require.NotEmpty(t, item.Reason)
		}
	}
	for _, angle := range []string{"a", "b", "c", "d", "e", "f"} {
		require.Equal(t, "other.go", preview.CarryUnits[angle][0]["path"])
	}
}

func tc005ReopenAngleInput(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var units map[string][]map[string]any
	require.NoError(t, json.Unmarshal(data, &units))
	for _, angle := range []string{"a", "b", "c", "d", "e", "f"} {
		impact := tc005UnitByPath(t, units[angle], "impact.go")
		if angle == "a" || angle == "b" {
			impact["inputs"] = []string{"candidate.go"}
		} else {
			impact["inputs"] = []string{}
		}
	}
	data, err = json.Marshal(units)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0600))
}

func tc005UnitByPath(t *testing.T, units []map[string]any, path string) map[string]any {
	t.Helper()
	for _, unit := range units {
		if unit["path"] == path {
			return unit
		}
	}
	t.Fatalf("unit %s missing", path)
	return nil
}

func tc005AssertMixedPreview(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var preview struct {
		FreshCount    int `json:"fresh_count"`
		CarriedCount  int `json:"carried_count"`
		ReopenedCount int `json:"reopened_count"`
		Units         []struct {
			Path        string `json:"path"`
			Angle       string `json:"angle"`
			Disposition string `json:"disposition"`
			Reason      string `json:"reason"`
		} `json:"units"`
	}
	require.NoError(t, json.Unmarshal(data, &preview))
	paths := map[string]bool{}
	angles := map[string]string{}
	for _, unit := range preview.Units {
		require.Contains(t, []string{"fresh", "carried"}, unit.Disposition)
		paths[unit.Path] = true
		if unit.Path == "candidate.go" || unit.Path == "docs/plan/bugs/B001.repair-plan.md" {
			require.Equal(t, "fresh", unit.Disposition)
			require.Equal(t, "no declared closed inputs", unit.Reason)
		}
		if unit.Path == "other.go" {
			require.Equal(t, "carried", unit.Disposition)
			require.Empty(t, unit.Reason)
		}
		if unit.Path == "impact.go" {
			angles[unit.Angle] = unit.Disposition
			if unit.Angle == "a" || unit.Angle == "b" {
				require.Contains(t, unit.Reason, "declared input")
			}
		}
	}
	require.Equal(t, map[string]string{"a": "fresh", "b": "fresh", "c": "carried", "d": "carried", "e": "carried", "f": "carried"}, angles)
	require.Len(t, paths, 4)
	require.Equal(t, 1, preview.CarriedCount)
	require.Equal(t, 1, preview.ReopenedCount)
	require.Equal(t, 3, preview.FreshCount)
}

func tc005AssertAppliedPacket(t *testing.T, dir string, receipt *gaterun.CaptureReceipt, mode string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(receipt.CandidateRoot, ".shark", "angles.json"))
	require.NoError(t, err)
	var angles map[string]struct {
		Reviewed []string `json:"reviewed_files"`
		Carried  []struct {
			Path string `json:"path"`
		} `json:"carried_units"`
	}
	require.NoError(t, json.Unmarshal(data, &angles))
	for _, angle := range []string{"a", "b", "c", "d", "e", "f"} {
		require.Contains(t, angles[angle].Reviewed, "candidate.go")
	}
	if mode == "direct" {
		require.Contains(t, angles["a"].Reviewed, "other.go")
	} else if mode == "carry" {
		require.NotContains(t, angles["a"].Reviewed, "other.go")
		require.Equal(t, "other.go", angles["a"].Carried[0].Path)
	}
	record, exists, err := gaterun.ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, receipt.ScopeDigest, record.ScopeDigest)
	state, exists, err := gaterun.LoadOperationState(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, gaterun.PersistenceStateTransitioned, state.PersistenceState)
}
