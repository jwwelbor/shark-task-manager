package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/steprun"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type countingReader struct {
	r         io.Reader
	readCalls int
	bytesRead int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	c.readCalls++
	n, err := c.r.Read(p)
	c.bytesRead += int64(n)
	return n, err
}

type countingInventoryFile struct {
	file      untrackedInventoryFile
	overrideR io.Reader
	readCalls int
	bytesRead int64
}

func (c *countingInventoryFile) Read(p []byte) (int, error) {
	c.readCalls++
	src := io.Reader(c.file)
	if c.overrideR != nil {
		src = c.overrideR
	}
	n, err := src.Read(p)
	c.bytesRead += int64(n)
	return n, err
}

func (c *countingInventoryFile) Stat() (os.FileInfo, error) { return c.file.Stat() }
func (c *countingInventoryFile) Close() error               { return c.file.Close() }

func hookUntrackedInventoryOpen(t *testing.T, overrideByName map[string]io.Reader) map[string]*countingInventoryFile {
	t.Helper()
	orig := openUntrackedInventoryFile
	opened := make(map[string]*countingInventoryFile)
	openUntrackedInventoryFile = func(root *os.Root, name string, original os.FileInfo) (untrackedInventoryFile, error) {
		f, err := orig(root, name, original)
		if err != nil {
			return nil, err
		}
		wrapped := &countingInventoryFile{file: f, overrideR: overrideByName[name]}
		opened[name] = wrapped
		return wrapped, nil
	}
	t.Cleanup(func() { openUntrackedInventoryFile = orig })
	return opened
}

// TestTC12b_OversizedUntrackedFileFailsClosedWithoutFullRead verifies P1 & e1:
// untracked regular files exceeding per-file or remaining byte limits fail
// closed with errCandidateTooLarge with zero content reads, and a file that
// grows after Stat consumes at most declaredSize+1 bytes.
func TestTC12b_OversizedUntrackedFileFailsClosedWithoutFullRead(t *testing.T) {
	t.Run("oversized_per_file_reads_zero_bytes", func(t *testing.T) {
		dir := t.TempDir()
		f, err := os.Create(filepath.Join(dir, "huge.bin"))
		require.NoError(t, err)
		require.NoError(t, f.Truncate(defaultCandidateLimits.fileBytes+1))
		require.NoError(t, f.Close())

		opened := hookUntrackedInventoryOpen(t, nil)
		_, err = hashUntrackedOutsideRunner(dir, []string{"huge.bin"})
		require.ErrorIs(t, err, errCandidateTooLarge)
		require.Contains(t, opened, "huge.bin")
		assert.Zero(t, opened["huge.bin"].readCalls, "oversized file must never have Read called")
		assert.Zero(t, opened["huge.bin"].bytesRead, "oversized file must read 0 content bytes")
	})

	t.Run("oversized_remaining_budget_reads_zero_bytes", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "a.bin"), []byte("123456"), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "b.bin"), []byte("123456"), 0o644))

		opened := hookUntrackedInventoryOpen(t, nil)
		_, err := hashUntrackedOutsideRunnerWithLimits(dir, []string{"a.bin", "b.bin"}, candidateLimits{untracked: 10, fileBytes: 10, totalBytes: 10})
		require.ErrorIs(t, err, errCandidateTooLarge)
		require.Contains(t, opened, "b.bin")
		assert.Zero(t, opened["b.bin"].readCalls, "file exceeding remaining budget must never have Read called")
		assert.Zero(t, opened["b.bin"].bytesRead)
	})

	t.Run("growth_after_stat_reads_at_most_declared_plus_one", func(t *testing.T) {
		dir := t.TempDir()
		const declaredSize = 6
		require.NoError(t, os.WriteFile(filepath.Join(dir, "grow.bin"), bytes.Repeat([]byte("a"), declaredSize), 0o644))

		grownPayload := bytes.Repeat([]byte("x"), 4096)
		opened := hookUntrackedInventoryOpen(t, map[string]io.Reader{"grow.bin": bytes.NewReader(grownPayload)})
		_, err := hashUntrackedOutsideRunner(dir, []string{"grow.bin"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "file grew past 6 bytes")
		require.Contains(t, opened, "grow.bin")
		assert.LessOrEqual(t, opened["grow.bin"].bytesRead, int64(declaredSize+1))
		assert.Equal(t, int64(declaredSize+1), opened["grow.bin"].bytesRead)
	})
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
		const declaredSize = 6
		cr := &countingReader{r: bytes.NewReader(bytes.Repeat([]byte("g"), 4096))}
		err := streamFramedReaderHash(sha256.New(), cr, declaredSize)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "file grew past 6 bytes")
		assert.LessOrEqual(t, cr.bytesRead, int64(declaredSize+1))
		assert.Equal(t, int64(declaredSize+1), cr.bytesRead)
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

type routedQuestionFailureCase struct {
	name             string
	stdout           string
	persistErr       error
	refreshErr       error
	wantClass        routing.FailureClass
	wantPersistCalls int
}

// TestTCSR_RoutedQuestionFailureClassAndNoFallback verifies R4 angle E:
// a routed Question stage distinguishes malformed QUESTION_RESPONSE_JSON
// (persisted FailureInvalidOutput) from valid output whose response write or
// post-write refresh fails (persisted FailureUnrecognized), with zero fallback
// dispatches to candidate 2 in every case.
func TestTCSR_RoutedQuestionFailureClassAndNoFallback(t *testing.T) {
	cases := []routedQuestionFailureCase{
		{
			name:             "malformed_question_response_json",
			stdout:           "QUESTION_RESPONSE_JSON: {not-json",
			wantClass:        routing.FailureInvalidOutput,
			wantPersistCalls: 0,
		},
		{
			name:             "valid_output_response_write_fails",
			stdout:           b106ValidQuestionWorkerReply,
			persistErr:       errors.New("sqlite write locked"),
			wantClass:        routing.FailureUnrecognized,
			wantPersistCalls: 1,
		},
		{
			name:             "valid_output_refresh_fails",
			stdout:           b106ValidQuestionWorkerReply,
			refreshErr:       errors.New("db refresh failed"),
			wantClass:        routing.FailureUnrecognized,
			wantPersistCalls: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runRoutedQuestionFailureClassCase(t, tc)
		})
	}
}

func runRoutedQuestionFailureClassCase(t *testing.T, tc routedQuestionFailureCase) {
	t.Helper()
	sqlDB, err := db.InitDB(filepath.Join(t.TempDir(), "question.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	stepRepo := steprun.NewRepository(dbconn.NewDB(sqlDB))

	claudeCalls, codexCalls, persistCalls := 0, 0, 0
	ctrl := newRoutedQuestionFailureController(t, tc, stepRepo, &claudeCalls, &codexCalls, &persistCalls)

	res := ctlRun(t, ctrl, "Q001", RunOptions{EntityType: "question", SessionID: "session-alice", RunID: "run-q-r4"})
	assert.Equal(t, "failed", res.Outcome)
	assert.Equal(t, 1, claudeCalls)
	assert.Zero(t, codexCalls, "admitted Question handoff failure must never fall back to candidate 2")
	assert.Equal(t, tc.wantPersistCalls, persistCalls)

	var count int
	require.NoError(t, sqlDB.QueryRow(`SELECT COUNT(*) FROM step_runs`).Scan(&count))
	require.Equal(t, 1, count)
	row, err := stepRepo.GetByID(context.Background(), 1)
	require.NoError(t, err)
	assert.Equal(t, models.EntityTypeQuestion, row.EntityType)
	assert.Equal(t, "Q001", row.EntityKey)
	assert.Equal(t, "open", row.Step)
	assert.Equal(t, models.StepRunResultPartwayFailed, row.Result)
	assert.Equal(t, string(tc.wantClass), row.FailureClass)
	assert.NotNil(t, row.EndedAt)
}

func newRoutedQuestionFailureController(
	t *testing.T,
	tc routedQuestionFailureCase,
	stepRepo services.StepRunRepository,
	claudeCalls, codexCalls, persistCalls *int,
) *RunController {
	t.Helper()
	reads := 0
	tr := &MockTransitioner{GetNextStatusFunc: func(_ context.Context, key string) (*services.NextStatusInfo, error) {
		reads++
		if reads > 1 && tc.refreshErr != nil {
			return nil, tc.refreshErr
		}
		info := ctlNextInfo("open", "answering")
		info.EntityKey = key
		return info, nil
	}}
	return ctlNewRunController(t, RunControllerDeps{
		Transitioner: tr,
		Placeholders: &MockPlaceholderGen{GenerateFunc: func(context.Context, string) (map[string]string, error) {
			return map[string]string{"current_responder": "alice"}, nil
		}},
		ActionSvc:   questionClassActionSvc("balanced"),
		WorkflowSvc: defaultWorkflowSvc(),
		Dispatchers: map[string]AgentDispatcher{
			"claude": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
				*claudeCalls++
				return &DispatchResult{ExitCode: 0, Stdout: tc.stdout}, nil
			}},
			"codex": &MockDispatcher{DispatchFunc: func(context.Context, DispatchInput) (*DispatchResult, error) {
				*codexCalls++
				return &DispatchResult{ExitCode: 0, Stdout: b106ValidQuestionWorkerReply}, nil
			}},
		},
		QuestionResponses: QuestionResponsePersisterFunc(func(context.Context, QuestionResponseHandoff) error {
			*persistCalls++
			return tc.persistErr
		}),
		Router: newTestRouteService(t, `{"routing":{"classes":{"balanced":["claude:m1","codex:m2"]}}}`, stepRepo),
	})
}

func questionClassActionSvc(class string) *MockActionService {
	return &MockActionService{
		GetStatusActionFunc: func(context.Context, string) (*config.OrchestratorAction, error) {
			return &config.OrchestratorAction{Action: config.ActionSpawnAgent, AgentType: "responder", Class: class}, nil
		},
		GetStatusActionPopulatedFunc: func(context.Context, string, map[string]string) (*config.PopulatedAction, error) {
			return &config.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: "responder", Class: class}, nil
		},
	}
}
