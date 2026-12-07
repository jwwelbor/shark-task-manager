package contracts

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/stretchr/testify/require"
)

// TestE42I01_DeterministicCheckEvidenceContract covers the F01 producer.
// F02-001 owns the production blocker-set consumer and I-01 closure.
func TestE42I01_DeterministicCheckEvidenceContract(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "pass", true: "fail"}[fail], func(t *testing.T) {
			fixture := prepareBugPlanApprovalFixture(t)
			attachPlanApprovalEvidence(t, fixture)
			fixture.write("approved")
			fixture.shark("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "tc009-approval", "--session", "fixture-session")
			fixture.shark("status", "advance", "B001", "--outcome", "pass", "--session", "fixture-session")
			fixture.write("pass") // Capture worker success before any candidate mutation.
			worker := filepath.Join(t.TempDir(), "worker")
			tc009Git(t, fixture.project, nil, "worktree", "add", "--detach", worker, "HEAD")
			content := "package p\n"
			if fail {
				content = strings.Repeat(content, 501)
			}
			require.NoError(t, os.WriteFile(filepath.Join(worker, "changed file.go"), []byte(content), 0600))
			tree := tc009IndependentTree(t, worker, fixture.baseline)
			fixture.shark("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "tc009-development", "--session", "fixture-session", "--workdir", worker)
			tc009AssertExactEvidence(t, fixture, tree, fail)
			if fail {
				assertE42I01ConsumerHistory(t, fixture, worker)
			}
			status := "code_review"
			var bug struct {
				Status string `json:"status"`
			}
			require.NoError(t, json.Unmarshal(fixture.shark("get", "B001"), &bug))
			require.Equal(t, status, bug.Status)
			if !fail {
				assertTC009StaleCandidateRejected(t, fixture, worker)
			}
		})
	}
	t.Run("marker-filename", tc009MarkerFilename)
	t.Run("alternate-baseline", tc009IndependentBaselineChangeRejected)
	t.Run("persisted-summary-boundary", tc009PersistedSummaryBoundary)
	t.Run("ordinary-without-check-identity", testE42I01MissingCheckIdentityDoesNotSynthesizeBlocker)
}

func assertE42I01ConsumerHistory(t *testing.T, fixture *bugPlanApprovalFixture, worker string) {
	t.Helper()
	reader := runner.GateResultHistoryReader{Notes: contractGateNotes{fixture: fixture}}
	failRun := func(runID string) {
		fixture.shark("run", "B001", "--apply-result", fixture.resultPath, "--run-id", runID, "--session", "fixture-session", "--workdir", worker)
	}
	window, err := reader.ReadGateReworkWindow(context.Background(), fixture.project, models.EntityTypeBug, "B001", "development")
	require.NoError(t, err)
	require.Len(t, window, 1)
	require.Equal(t, map[string]struct{}{"go-file-length-500": {}}, window[0].Blockers)
	fixture.write("pass")
	failRun("tc009-development-repeat")
	repeated, err := reader.ReadGateReworkWindow(context.Background(), fixture.project, models.EntityTypeBug, "B001", "development")
	require.NoError(t, err)
	require.Len(t, repeated, 2)
	expectedCheckIdentity := map[string]struct{}{"go-file-length-500": {}}
	require.Equal(t, expectedCheckIdentity, repeated[0].Blockers)
	require.Equal(t, expectedCheckIdentity, repeated[1].Blockers)
	require.False(t, runner.ReworkHistoryMadeProgress(tc009BlockerSets(repeated)))
	require.NoError(t, os.WriteFile(filepath.Join(worker, "changed file.go"), []byte("package p\n"), 0600))
	fixture.write("pass")
	failRun("tc009-development-corrected")
	corrected, err := reader.ReadGateReworkWindow(context.Background(), fixture.project, models.EntityTypeBug, "B001", "development")
	require.NoError(t, err)
	require.Len(t, corrected, 3)
	require.Empty(t, corrected[2].Blockers)
	require.True(t, runner.ReworkHistoryMadeProgress(tc009BlockerSets(corrected)))
}

func tc009BlockerSets(window []runner.GateReworkEntry) []map[string]struct{} {
	sets := make([]map[string]struct{}, 0, len(window))
	for _, entry := range window {
		sets = append(sets, entry.Blockers)
	}
	return sets
}

func setE42I01OrdinaryFinding(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var envelope map[string]any
	require.NoError(t, json.Unmarshal(data, &envelope))
	gateResult, ok := envelope["gate_result"].(map[string]any)
	require.True(t, ok)
	gateResult["findings"] = []any{map[string]any{
		"severity": "blocker", "class_key": "ordinary", "class_statement": "ordinary issue remains open",
		"fingerprint": "ordinary-finding-42", "disposition": "open",
	}}
	data, err = json.Marshal(envelope)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0600))
}

func testE42I01MissingCheckIdentityDoesNotSynthesizeBlocker(t *testing.T) {
	fixture := prepareBugPlanApprovalFixture(t)
	attachPlanApprovalEvidence(t, fixture)
	fixture.write("approved")
	fixture.shark("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "tc009-missing-approval", "--session", "fixture-session")
	fixture.shark("status", "advance", "B001", "--outcome", "pass", "--session", "fixture-session")
	fixture.write("fail")
	setE42I01OrdinaryFinding(t, fixture.resultPath)
	fixture.shark("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "tc009-missing-check-identity", "--session", "fixture-session")
	reader := runner.GateResultHistoryReader{Notes: contractGateNotes{fixture: fixture}}
	window, err := reader.ReadGateReworkWindow(context.Background(), fixture.project, models.EntityTypeBug, "B001", "development")
	require.NoError(t, err)
	require.Len(t, window, 1)
	require.Equal(t, map[string]struct{}{"ordinary-finding-42": {}}, window[0].Blockers)
	var notes []struct {
		Metadata string `json:"metadata"`
	}
	require.NoError(t, json.Unmarshal(fixture.shark("bug", "notes", "B001"), &notes))
	foundRun, foundCheck := false, false
	for _, note := range notes {
		var metadata struct {
			RunID    string `json:"run_id"`
			Evidence []struct {
				Kind string `json:"kind"`
			} `json:"evidence"`
		}
		if json.Unmarshal([]byte(note.Metadata), &metadata) != nil || metadata.RunID != "tc009-missing-check-identity" {
			continue
		}
		foundRun = true
		for _, evidence := range metadata.Evidence {
			foundCheck = foundCheck || evidence.Kind == "deterministic_check"
		}
	}
	require.True(t, foundRun)
	require.False(t, foundCheck)
}

type contractGateNotes struct{ fixture *bugPlanApprovalFixture }

func (r contractGateNotes) ListNotes(_ context.Context, entityType models.EntityType, entityKey string, _ []string) ([]*models.EntityNote, error) {
	var notes []*models.EntityNote
	if err := json.Unmarshal(r.fixture.shark(string(entityType), "notes", entityKey), &notes); err != nil {
		return nil, err
	}
	return notes, nil
}

func assertTC009StaleCandidateRejected(t *testing.T, fixture *bugPlanApprovalFixture, worker string) {
	t.Helper()
	args := []string{"run", "B001", "--apply-result", fixture.resultPath, "--run-id", "tc009-development", "--session", "fixture-session", "--workdir", worker, "--db", fixture.dbPath, "--json"}
	beforeNotes, beforeHistory := fixture.shark("bug", "notes", "B001"), fixture.shark("history", "B001")
	run := func() ([]byte, error) {
		cmd := exec.Command(fixture.binary, args...)
		cmd.Dir = fixture.project
		return cmd.CombinedOutput()
	}
	output, err := run()
	require.NoError(t, err, string(output))
	require.Equal(t, beforeNotes, fixture.shark("bug", "notes", "B001"))
	require.Equal(t, beforeHistory, fixture.shark("history", "B001"))
	oldTree := tc009IndependentTree(t, worker, fixture.baseline)
	require.NoError(t, os.WriteFile(filepath.Join(worker, "changed file.go"), []byte("package q\n"), 0600))
	require.NotEqual(t, oldTree, tc009IndependentTree(t, worker, fixture.baseline))
	output, err = run()
	require.Error(t, err, string(output))
	require.Contains(t, strings.ToLower(string(output)), "operation_digest mismatch")
	require.Equal(t, beforeNotes, fixture.shark("bug", "notes", "B001"))
	require.Equal(t, beforeHistory, fixture.shark("history", "B001"))
}

func tc009IndependentBaselineChangeRejected(t *testing.T) {
	f := prepareBugPlanApprovalFixture(t)
	attachPlanApprovalEvidence(t, f)
	f.write("approved")
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "baseline-approval", "--session", "fixture-session")
	f.shark("status", "advance", "B001", "--outcome", "pass", "--session", "fixture-session")
	f.write("pass")
	data, err := os.ReadFile(f.resultPath)
	require.NoError(t, err)
	alternate := tc009Git(t, f.project, nil, "rev-parse", "HEAD")
	require.NotEqual(t, f.baseline, alternate)
	data = []byte(strings.ReplaceAll(string(data), f.baseline, alternate))
	require.NoError(t, os.WriteFile(f.resultPath, data, 0600))
	cmd := exec.Command(f.binary, "run", "B001", "--apply-result", f.resultPath, "--run-id", "stale-baseline", "--session", "fixture-session", "--workdir", f.project, "--db", f.dbPath, "--json")
	cmd.Dir = f.project
	beforeNotes := f.shark("bug", "notes", "B001")
	beforeHistory := f.shark("history", "B001")
	output, runErr := cmd.CombinedOutput()
	require.Error(t, runErr, string(output))
	require.Contains(t, strings.ToLower(string(output)), "baseline")
	require.Equal(t, beforeNotes, f.shark("bug", "notes", "B001"))
	require.Equal(t, beforeHistory, f.shark("history", "B001"))
	var bug struct {
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(f.shark("get", "B001"), &bug))
	require.Equal(t, "development", bug.Status)
}

func tc009PersistedSummaryBoundary(t *testing.T) {
	f := prepareBugPlanApprovalFixture(t)
	attachPlanApprovalEvidence(t, f)
	f.write("approved")
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "bounds-approval", "--session", "fixture-session")
	f.shark("status", "advance", "B001", "--outcome", "pass", "--session", "fixture-session")
	for i := 0; i < 8; i++ {
		name := fmt.Sprintf("a-%02d-%s.go", i, strings.Repeat("x", 28))
		require.NoError(t, os.WriteFile(filepath.Join(f.project, name), []byte("package p\n"), 0600))
	}
	long := filepath.Join("z-"+strings.Repeat("x", 140), strings.Repeat("y", 140), strings.Repeat("z", 140)+".go")
	path := filepath.Join(f.project, long)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
	require.NoError(t, os.WriteFile(path, []byte(strings.Repeat("package p\n", 501)), 0600))
	f.write("pass")
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "bounds-development", "--session", "fixture-session", "--workdir", f.project)
	summary := tc009ReadCheckSummary(t, f)
	require.LessOrEqual(t, len(summary), 1000)
	require.Contains(t, summary, "changed_paths_truncated=true")
	for _, line := range strings.Split(summary, "\n") {
		if strings.HasPrefix(line, "changed_path_hex=") {
			_, err := hex.DecodeString(strings.TrimPrefix(line, "changed_path_hex="))
			require.NoError(t, err)
		}
	}
}

func tc009ReadCheckSummary(t *testing.T, f *bugPlanApprovalFixture) string {
	t.Helper()
	var notes []struct {
		Metadata string `json:"metadata"`
	}
	require.NoError(t, json.Unmarshal(f.shark("bug", "notes", "B001"), &notes))
	for _, note := range notes {
		var metadata struct {
			Evidence []struct {
				Kind    string `json:"kind"`
				Summary string `json:"summary"`
			} `json:"evidence"`
		}
		if json.Unmarshal([]byte(note.Metadata), &metadata) != nil {
			continue
		}
		for _, ref := range metadata.Evidence {
			if ref.Kind == "deterministic_check" {
				return ref.Summary
			}
		}
	}
	t.Fatal("persisted deterministic check absent")
	return ""
}

func tc009Git(t *testing.T, root string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), env...)
	data, err := cmd.CombinedOutput()
	require.NoError(t, err, string(data))
	return strings.TrimSpace(string(data))
}

func tc009IndependentTree(t *testing.T, root, baseline string) string {
	t.Helper()
	index := filepath.Join(t.TempDir(), "index")
	env := []string{"GIT_INDEX_FILE=" + index}
	tc009Git(t, root, env, "read-tree", baseline)
	tc009Git(t, root, env, "add", "-A", "--", ".")
	return tc009Git(t, root, env, "write-tree")
}

func tc009AssertExactEvidence(t *testing.T, f *bugPlanApprovalFixture, tree string, fail bool) {
	t.Helper()
	outcome := "pass"
	if fail {
		outcome = "fail"
	}
	path := "changed_path_hex=" + hex.EncodeToString([]byte("changed file.go"))
	reason := "passed"
	diagnostic := fmt.Sprintf("check-file-length %sed baseline=%s candidate_tree=%s changed_files=1\nreason=%s\n%s", outcome, f.baseline, tree, reason, path)
	if fail {
		diagnostic = fmt.Sprintf("check-file-length failed baseline=%s candidate_tree=%s changed_files=1\nreason=file_length_exceeded\nviolation_path_hex=%s\nline_counts=baseline:0,candidate:501,limit:500\n%s", f.baseline, tree, hex.EncodeToString([]byte("changed file.go")), path)
	}
	expected := fmt.Sprintf("run_id=tc009-development check=go-file-length-500 baseline=%s candidate_tree=%s outcome=%s changed_files=1 output=%s", f.baseline, tree, outcome, diagnostic)
	require.Equal(t, expected, tc009ReadSelectedCheck(t, f, "tc009-development"))
}

func tc009ReadSelectedCheck(t *testing.T, f *bugPlanApprovalFixture, runID string) string {
	t.Helper()
	var notes []struct {
		Metadata string `json:"metadata"`
	}
	require.NoError(t, json.Unmarshal(f.shark("bug", "notes", "B001"), &notes))
	matches := []string{}
	for _, note := range notes {
		var meta struct {
			RunID    string `json:"run_id"`
			Evidence []struct {
				Kind    string `json:"kind"`
				Pointer string `json:"pointer"`
				Summary string `json:"summary"`
			} `json:"evidence"`
		}
		if json.Unmarshal([]byte(note.Metadata), &meta) != nil || meta.RunID != runID {
			continue
		}
		for _, ref := range meta.Evidence {
			if ref.Kind == "deterministic_check" {
				require.Equal(t, "go-file-length-500", ref.Pointer)
				matches = append(matches, ref.Summary)
			}
		}
	}
	require.Len(t, matches, 1)
	return matches[0]
}

func tc009MarkerFilename(t *testing.T) {
	f := prepareBugPlanApprovalFixture(t)
	attachPlanApprovalEvidence(t, f)
	f.write("approved")
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "marker-approval", "--session", "fixture-session")
	f.shark("status", "advance", "B001", "--outcome", "pass", "--session", "fixture-session")
	f.write("pass")
	worker := filepath.Join(t.TempDir(), "worker")
	tc009Git(t, f.project, nil, "worktree", "add", "--detach", worker, "HEAD")
	require.NoError(t, os.WriteFile(filepath.Join(worker, "api_key.go"), []byte(strings.Repeat("package p\n", 501)), 0600))
	tree := tc009IndependentTree(t, worker, f.baseline)
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "marker-development", "--session", "fixture-session", "--workdir", worker)
	summary := tc009ReadSelectedCheck(t, f, "marker-development")
	require.Contains(t, summary, "candidate_tree="+tree)
	require.Contains(t, summary, "changed_path_hex=6170695f6b65792e676f")
	require.NotContains(t, strings.ToLower(summary), "api_key")
}
