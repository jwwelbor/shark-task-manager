package contracts

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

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
			content := "package p\n"
			if fail {
				content = strings.Repeat(content, 501)
			}
			require.NoError(t, os.WriteFile(filepath.Join(fixture.project, "changed file.go"), []byte(content), 0600))
			fixture.shark("run", "B001", "--apply-result", fixture.resultPath, "--run-id", "tc009-development", "--session", "fixture-session", "--workdir", fixture.project)
			notes := fixture.shark("bug", "notes", "B001")
			var parsed []struct {
				Metadata string `json:"metadata"`
			}
			require.NoError(t, json.Unmarshal(notes, &parsed))
			var evidence string
			for _, note := range parsed {
				if strings.Contains(note.Metadata, "deterministic_check") {
					evidence = note.Metadata
				}
			}
			require.NotEmpty(t, evidence, string(notes))
			for _, field := range []string{"go-file-length-500", "run_id=tc009-development", "baseline=" + fixture.baseline, "candidate_tree=", "changed_files=1", "changed_path_hex=" + hex.EncodeToString([]byte("changed file.go"))} {
				require.Contains(t, evidence, field)
			}
			outcome := "outcome=pass"
			status := "code_review"
			if fail {
				outcome = "outcome=fail"
				status = "development"
			}
			require.Contains(t, evidence, outcome)
			var bug struct {
				Status string `json:"status"`
			}
			require.NoError(t, json.Unmarshal(fixture.shark("get", "B001"), &bug))
			require.Equal(t, status, bug.Status)
			if !fail {
				assertTC009StaleCandidateRejected(t, fixture)
			}
		})
	}
}

func assertTC009StaleCandidateRejected(t *testing.T, fixture *bugPlanApprovalFixture) {
	t.Helper()
	err := os.WriteFile(filepath.Join(fixture.project, "changed file.go"), []byte(strings.Repeat("package p\n", 501)), 0600)
	require.NoError(t, err)
	cmd := exec.Command(fixture.binary, "run", "B001", "--apply-result", fixture.resultPath, "--run-id", "tc009-development", "--session", "fixture-session", "--workdir", fixture.project, "--db", fixture.dbPath, "--json")
	cmd.Dir = fixture.project
	output, err := cmd.CombinedOutput()
	require.Error(t, err, string(output))
	var bug struct {
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(fixture.shark("get", "B001"), &bug))
	require.Equal(t, "code_review", bug.Status)
}

func TestTC009_IndependentBaselineChangeRejected(t *testing.T) {
	f := prepareBugPlanApprovalFixture(t)
	attachPlanApprovalEvidence(t, f)
	f.write("approved")
	f.shark("run", "B001", "--apply-result", f.resultPath, "--run-id", "baseline-approval", "--session", "fixture-session")
	f.shark("status", "advance", "B001", "--outcome", "pass", "--session", "fixture-session")
	f.write("pass")
	data, err := os.ReadFile(f.resultPath)
	require.NoError(t, err)
	data = []byte(strings.ReplaceAll(string(data), f.baseline, strings.Repeat("a", 40)))
	require.NoError(t, os.WriteFile(f.resultPath, data, 0600))
	cmd := exec.Command(f.binary, "run", "B001", "--apply-result", f.resultPath, "--run-id", "stale-baseline", "--session", "fixture-session", "--workdir", f.project, "--db", f.dbPath, "--json")
	cmd.Dir = f.project
	_, _ = cmd.CombinedOutput() // A rejection or configured failure both prevent review.
	var bug struct {
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(f.shark("get", "B001"), &bug))
	require.Equal(t, "development", bug.Status)
}

func TestTC009_PersistedSummaryBoundary(t *testing.T) {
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
	require.Len(t, summary, 1000)
	require.Contains(t, summary, "[output truncated]")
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
