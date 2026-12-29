package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTC12b_OversizedUntrackedFileFailsClosedWithoutFullRead verifies P1:
// untracked regular files exceeding defaultCandidateLimits.fileBytes fail
// closed with errCandidateTooLarge during snapshot capture instead of being
// read whole into memory.
func TestTC12b_OversizedUntrackedFileFailsClosedWithoutFullRead(t *testing.T) {
	dir := t.TempDir()
	bigPath := filepath.Join(dir, "huge.bin")
	f, err := os.Create(bigPath)
	require.NoError(t, err)
	require.NoError(t, f.Truncate(defaultCandidateLimits.fileBytes+1))
	require.NoError(t, f.Close())

	_, err = hashUntrackedOutsideRunner(dir, []string{"huge.bin"})
	require.Error(t, err)
	assert.ErrorIs(t, err, errCandidateTooLarge)
}

// TestTC12b_StreamFramedReaderHashBoundaries verifies P1 streaming digest
// framing and fail-closed size-drift detection (exact, shrunk, grown, negative).
func TestTC12b_StreamFramedReaderHashBoundaries(t *testing.T) {
	t.Run("exact_size_matches_framed_bytes", func(t *testing.T) {
		payload := []byte("streamed-untracked-content")
		got, want := sha256.New(), sha256.New()
		require.NoError(t, streamFramedReaderHash(got, bytes.NewReader(payload), int64(len(payload))))
		writeFramedHashField(want, payload)
		assert.Equal(t, hex.EncodeToString(want.Sum(nil)), hex.EncodeToString(got.Sum(nil)))
	})

	t.Run("shrunk_reader_fails_closed", func(t *testing.T) {
		err := streamFramedReaderHash(sha256.New(), bytes.NewReader([]byte("short")), 10)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "short read")
	})

	t.Run("grown_reader_fails_closed", func(t *testing.T) {
		err := streamFramedReaderHash(sha256.New(), bytes.NewReader([]byte("longer-than-stat")), 6)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "file grew past 6 bytes")
	})

	t.Run("negative_size_fails_closed", func(t *testing.T) {
		err := streamFramedReaderHash(sha256.New(), bytes.NewReader(nil), -1)
		require.Error(t, err)
	})
}

// TestTC12b_UntrackedHashRespectsEntryAndTotalByteLimits verifies P1 total
// byte and untracked entry count bounds fail closed with errCandidateTooLarge.
func TestTC12b_UntrackedHashRespectsEntryAndTotalByteLimits(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("123456"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "b.txt"), []byte("123456"), 0o644))

	_, err := hashUntrackedOutsideRunnerWithLimits(dir, []string{"a.txt", "b.txt"}, candidateLimits{untracked: 1, fileBytes: 100, totalBytes: 100})
	assert.ErrorIs(t, err, errCandidateTooLarge)

	_, err = hashUntrackedOutsideRunnerWithLimits(dir, []string{"a.txt", "b.txt"}, candidateLimits{untracked: 10, fileBytes: 10, totalBytes: 10})
	assert.ErrorIs(t, err, errCandidateTooLarge)

	sum, err := hashUntrackedOutsideRunnerWithLimits(dir, []string{"a.txt", "b.txt"}, candidateLimits{untracked: 10, fileBytes: 10, totalBytes: 12})
	require.NoError(t, err)
	assert.NotEmpty(t, sum)
}

// TestTCSR_GateIngestFailureClassDistinguishesCoordinatorFromOutput verifies
// C2's sibling gate_ingest path: missing coordinator records FailureUnrecognized
// whereas invalid worker GateResult payload records FailureInvalidOutput.
func TestTCSR_GateIngestFailureClassDistinguishesCoordinatorFromOutput(t *testing.T) {
	cases := []struct {
		name      string
		withCoord bool
		stdout    string
		wantErr   string
		wantClass routing.FailureClass
	}{
		{
			name:      "missing_coordinator_is_unrecognized",
			stdout:    `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"ok"}}`,
			wantErr:   "GateResult v1 ingestion failed",
			wantClass: routing.FailureUnrecognized,
		},
		{
			name:      "invalid_gate_payload_is_invalid_output",
			withCoord: true,
			stdout:    "not json",
			wantErr:   "invalid worker-control envelope",
			wantClass: routing.FailureInvalidOutput,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runGateIngestFailureClassCase(t, tc.withCoord, tc.stdout, tc.wantErr, tc.wantClass)
		})
	}
}

func runGateIngestFailureClassCase(t *testing.T, withCoord bool, stdout, wantErr string, wantClass routing.FailureClass) {
	t.Helper()
	repo := newRouteMockStepRunRepo()
	tr := &e2eGateTransitioner{
		status:         map[string]string{"E07-F46": "todo"},
		resultContract: resultContractGateResultV1,
		outcomeRoles:   map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess},
		outcomes:       map[string]string{"pass": "completed"},
	}
	var gate *GateIngestDeps
	if withCoord {
		notes := &fakeNoteWriter{}
		coord := gatepersist.NewCoordinator(notes, notes, fakeHistoryReader{}, fakeStatusValidator{valid: map[string]bool{"todo": true, "completed": true}}, tr, tr, &fakeLeaseReleaser{}, tr)
		gate = &GateIngestDeps{Coordinator: coord}
	}
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: tr,
		ActionSvc:    classActionSvc("balanced", "", nil),
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers: map[string]AgentDispatcher{"claude": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
			return &DispatchResult{ExitCode: 0, Stdout: stdout}, nil
		}}},
		GateIngest: gate,
		Router:     newTestRouteService(t, `{}`, repo),
	})
	res := ctlRun(t, ctrl, "E07-F46", RunOptions{EntityType: "feature", ProjectRoot: t.TempDir(), RunID: "run-c2-gate", SessionID: "sess-c2"})
	assert.Equal(t, "failed", res.Outcome)
	assert.Contains(t, res.Error, wantErr)
	require.Len(t, repo.rows, 1)
	assert.Equal(t, models.StepRunResultPartwayFailed, repo.rows[0].Result)
	assert.Equal(t, string(wantClass), repo.rows[0].FailureClass)
}
