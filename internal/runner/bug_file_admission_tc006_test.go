package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestTC006_AdmissionPersistsCandidateCheck(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			root, baseline := newFilePrecheckRepo(t)
			for i := 0; i < 40; i++ {
				writePrecheckFile(t, root, fmt.Sprintf("file-%03d.go", i), "package p\n")
			}
			if fail {
				writePrecheckFile(t, root, "oversized.go", strings.Repeat("package p\n", 501))
				writePrecheckFile(t, root, "Makefile", "check-file-length:\n\t@true\n")
			}
			env := successfulDevelopmentEnvelope(baseline)
			data, err := json.Marshal(env)
			require.NoError(t, err)
			notes := &fakeNoteWriter{}
			transition := &fakeTransitioner{status: map[string]string{"B001": "development"}}
			coordinator := gatepersist.NewCoordinator(notes, fakeNoteReader{}, fakeHistoryReader{}, fakeStatusValidator{valid: map[string]bool{"development": true, "code_review": true}}, transition, transition, &fakeLeaseReleaser{}, transition)
			req := GateIngestRequest{EnvelopeBytes: data, Coordinator: coordinator, ProjectRoot: root, WorkingDir: root, RunID: "tc006", EntityKey: "B001", EntityType: models.EntityTypeBug, SourceStatus: "development", Gate: "development", Session: gatepersist.Session{ID: "test"}, OutcomeRoles: map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess, "fail": gateresult.RoleRouteRework}, Outcomes: map[string]string{"pass": "code_review", "fail": "development"}}
			result, err := IngestGateResult(context.Background(), req)
			require.NoError(t, err)
			expected := "pass"
			if fail {
				expected = "fail"
			}
			require.Equal(t, expected, result.OutcomeKey)
			var metadata string
			for _, note := range notes.notes {
				if strings.Contains(note.metadata, "deterministic_check") {
					metadata = note.metadata
				}
			}
			require.NotEmpty(t, metadata)
			require.Contains(t, metadata, "baseline="+baseline)
			require.Contains(t, metadata, "candidate_tree=")
			require.Contains(t, metadata, "changed_paths_truncated=true")
		})
	}
}

func TestTC009_EvidenceSummaryRetainsCompletePathRecords(t *testing.T) {
	check := bugFileCheckResult{Baseline: strings.Repeat("a", 40), CandidateTree: strings.Repeat("b", 40), ChangedFiles: "1", Output: "changed_path_hex=" + strings.Repeat("aa", 500) + "\nlong diagnostic", Passed: false}
	ref := makeBugFileCheckEvidence("tc009", check)
	require.LessOrEqual(t, len(ref.Summary), 1000)
	require.Contains(t, ref.Summary, "truncated")
	for _, part := range strings.Fields(ref.Summary) {
		if strings.HasPrefix(part, "changed_path_hex=") {
			require.Equal(t, 0, len(strings.TrimPrefix(part, "changed_path_hex="))%2)
		}
	}
}

func TestTC009_OutputBoundaries(t *testing.T) {
	for _, n := range []int{4096, 4097} {
		var output boundedCommandOutput
		_, err := output.Write([]byte(strings.Repeat("x", n)))
		require.NoError(t, err)
		require.Equal(t, n > 4096, output.truncated)
		require.Equal(t, min(n, 4096), output.data.Len())
	}
	for _, n := range []int{1000, 1001} {
		result := truncateFileCheckSummary(strings.Repeat("x", n), 1000)
		require.LessOrEqual(t, len(result), 1000)
		require.Equal(t, n > 1000, strings.Contains(result, "truncated"))
	}
}

func TestTC006_CancellationDoesNotPersist(t *testing.T) {
	root, baseline := newFilePrecheckRepo(t)
	env := successfulDevelopmentEnvelope(baseline)
	data, err := json.Marshal(env)
	require.NoError(t, err)
	notes := &fakeNoteWriter{}
	transition := &fakeTransitioner{status: map[string]string{"B001": "development"}}
	coordinator := gatepersist.NewCoordinator(notes, fakeNoteReader{}, fakeHistoryReader{}, fakeStatusValidator{valid: map[string]bool{"development": true, "code_review": true}}, transition, transition, &fakeLeaseReleaser{}, transition)
	req := GateIngestRequest{EnvelopeBytes: data, Coordinator: coordinator, ProjectRoot: root, WorkingDir: root, RunID: "cancelled", EntityKey: "B001", EntityType: models.EntityTypeBug, SourceStatus: "development", Gate: "development", Session: gatepersist.Session{ID: "test"}, OutcomeRoles: map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess, "fail": gateresult.RoleRouteRework}, Outcomes: map[string]string{"pass": "code_review", "fail": "development"}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = IngestGateResult(ctx, req)
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, notes.notes)
	require.Equal(t, "development", transition.status["B001"])
}

func TestTC009_StopsBeforePartialLaterPath(t *testing.T) {
	value := "identity\nchanged_path_hex=6162\nchanged_path_hex=" + strings.Repeat("ab", 500) + "\nend"
	got := truncateFileCheckSummary(value, 1000)
	require.Contains(t, got, "changed_path_hex=6162\n")
	require.Equal(t, 1, strings.Count(got, "changed_path_hex="))
	require.Contains(t, got, "truncated")
}

func TestTC009_TruncatedPathKeyIsRemoved(t *testing.T) {
	value := "identity\nchanged_path_hex=6162\nchanged_path_hex=" + strings.Repeat("ab", 100)
	for _, size := range []int{len("identity\nchanged_path_hex=6162\nchanged_path_") + len(" [output truncated]")} {
		result := truncateFileCheckSummary(value, size)
		require.Contains(t, result, "changed_path_hex=6162\n")
		require.Contains(t, result, "[output truncated]")
		require.NotContains(t, result, "changed_path_ [output")
	}
}

func TestTC009_TruncatedViolationPathRecordIsRemoved(t *testing.T) {
	value := "identity\nviolation_path_hex=" + strings.Repeat("ab", 100) + "\nline_counts=baseline:0,candidate:501,limit:500"
	limit := len("identity\nviolation_path_hex=ab") + len(" [output truncated]")
	result := truncateFileCheckSummary(value, limit)
	require.Contains(t, result, "[output truncated]")
	require.NotContains(t, result, "violation_path_hex=")
	require.NotContains(t, result, "violation_path_")
}
