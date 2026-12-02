package entitydoc

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/stretchr/testify/require"
)

const (
	unlinkTargetID      = 4582
	unlinkCallerMarker  = "B112 unlink caller"
	unlinkBeginError    = "begin association removal transaction: "
	unlinkDeleteError   = "delete entity association: "
	unlinkVerifyError   = "verify entity association removal: "
	unlinkRollbackError = "rollback association removal transaction: "
)

func seedUnlinkTarget(t *testing.T, writer *sql.DB) (*EntityDocumentRepository, int64) {
	t.Helper()
	ctx := context.Background()
	database := dbconn.NewDB(writer)
	repo := NewEntityDocumentRepository(database)
	docID := createTestDocument(t, ctx, database, "Unlink target", "docs/unlink-target.md")
	require.NoError(t, repo.Link(ctx, models.EntityTypeTask, unlinkTargetID, docID, "specification"))
	return repo, docID
}

func unlinkCallerContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	ctx := context.WithValue(context.Background(), unlinkContextKey{}, unlinkCallerMarker)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	t.Cleanup(cancel)
	return ctx, cancel
}

func assertUnlinkCallerSteps(t *testing.T, trace *unlinkDriverTrace, ctx context.Context) {
	t.Helper()
	deadline, ok := ctx.Deadline()
	require.True(t, ok)
	// Each caller-bound stage records its context while the operation is live.
	trace.mu.Lock()
	defer trace.mu.Unlock()
	require.Equal(t, unlinkStep{name: "begin", marker: unlinkCallerMarker, deadline: deadline}, trace.steps[0])
	require.Equal(t, unlinkStep{name: "delete", marker: unlinkCallerMarker, deadline: deadline}, trace.steps[1])
	require.Equal(t, unlinkStep{name: "verify", marker: unlinkCallerMarker, deadline: deadline}, trace.steps[3])
}

func TestB112UnlinkCancellationInVerificationRollsBackAfterSuccessfulDelete(t *testing.T) {
	writer, path := newUnlinkTestDatabase(t)
	retryRepo, docID := seedUnlinkTarget(t, writer)
	before := readUnlinkAssociations(t, path, docID, docID)

	ctx, cancel := unlinkCallerContext(t)
	trace := &unlinkDriverTrace{
		rolledBack: make(chan struct{}, 1),
		verify: func(verifyCtx context.Context) error {
			cancel()
			return verifyCtx.Err()
		},
	}
	repo := openTracedUnlinkRepo(t, path, trace)
	err := repo.Unlink(ctx, models.EntityTypeTask, unlinkTargetID, docID)
	requireUnlinkError(t, err, unlinkVerifyError, context.Canceled)
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	waitForUnlinkRollback(t, trace)
	require.Equal(t, []string{"begin", "delete", "delete succeeded", "verify", "rollback", "rollback completed"}, trace.operationNames())
	assertUnlinkCallerSteps(t, trace, ctx)
	assertUnlinkRollbackAndRetry(t, retryRepo, path, docID, before)
}

func TestB112UnlinkCancellationReturnedByDeleteRollsBack(t *testing.T) {
	writer, path := newUnlinkTestDatabase(t)
	retryRepo, docID := seedUnlinkTarget(t, writer)
	before := readUnlinkAssociations(t, path, docID, docID)

	ctx, cancel := unlinkCallerContext(t)
	trace := &unlinkDriverTrace{
		rolledBack: make(chan struct{}, 1),
		afterDelete: func(deleteCtx context.Context) error {
			cancel()
			return deleteCtx.Err()
		},
	}
	repo := openTracedUnlinkRepo(t, path, trace)
	err := repo.Unlink(ctx, models.EntityTypeTask, unlinkTargetID, docID)
	requireUnlinkError(t, err, unlinkDeleteError, context.Canceled)
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	waitForUnlinkRollback(t, trace)
	require.Equal(t, []string{"begin", "delete", "delete succeeded", "rollback", "rollback completed"}, trace.operationNames())
	assertUnlinkRollbackAndRetry(t, retryRepo, path, docID, before)
}

func waitForUnlinkRollback(t *testing.T, trace *unlinkDriverTrace) {
	t.Helper()
	// Automatic rollback can win the race with Unlink's deferred cleanup.
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-trace.rolledBack:
	case <-timer.C:
		t.Fatal("SQLite rollback did not complete")
	}
}

func TestB112UnlinkVerificationFailureCompletesRollbackBeforeReturning(t *testing.T) {
	writer, path := newUnlinkTestDatabase(t)
	retryRepo, docID := seedUnlinkTarget(t, writer)
	before := readUnlinkAssociations(t, path, docID, docID)

	ctx, _ := unlinkCallerContext(t)
	verifyErr := errors.New("injected verification failure")
	trace := &unlinkDriverTrace{verify: func(context.Context) error { return verifyErr }}
	repo := openTracedUnlinkRepo(t, path, trace)
	err := repo.Unlink(ctx, models.EntityTypeTask, unlinkTargetID, docID)
	requireUnlinkError(t, err, unlinkVerifyError, verifyErr)
	require.NoError(t, ctx.Err())
	require.Equal(t, []string{"begin", "delete", "delete succeeded", "verify", "rollback", "rollback completed"}, trace.operationNames())
	assertUnlinkCallerSteps(t, trace, ctx)
	assertUnlinkRollbackAndRetry(t, retryRepo, path, docID, before)
}

func TestB112UnlinkStopsBeforeVerificationOnBeginOrDeleteFailure(t *testing.T) {
	beginErr := errors.New("injected begin failure")
	deleteErr := errors.New("injected delete failure")
	rollbackErr := errors.New("injected rollback failure")
	for _, tc := range []struct {
		name      string
		begin     error
		delete    error
		rollback  error
		wantErr   error
		prefix    string
		wantSteps []string
	}{
		{"begin", beginErr, nil, nil, beginErr, unlinkBeginError, []string{"begin"}},
		{"delete", nil, deleteErr, nil, deleteErr, unlinkDeleteError, []string{"begin", "delete", "rollback", "rollback completed"}},
		{"delete and rollback", nil, deleteErr, rollbackErr, deleteErr, unlinkDeleteError, []string{"begin", "delete", "rollback", "rollback completed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, path := newUnlinkTestDatabase(t)
			trace := &unlinkDriverTrace{beginErr: tc.begin, deleteErr: tc.delete, rollbackErr: tc.rollback}
			repo := openTracedUnlinkRepo(t, path, trace)
			err := repo.Unlink(context.Background(), models.EntityTypeTask, unlinkTargetID, 563)
			requireUnlinkError(t, err, tc.prefix, tc.wantErr)
			require.Equal(t, tc.wantSteps, trace.operationNames())
			if tc.rollback == nil {
				require.EqualError(t, err, tc.prefix+tc.wantErr.Error())
				return
			}
			require.ErrorIs(t, err, rollbackErr)
			require.EqualError(t, err, tc.prefix+tc.wantErr.Error()+"\n"+unlinkRollbackError+rollbackErr.Error())
		})
	}
}

func assertUnlinkRollbackAndRetry(t *testing.T, repo *EntityDocumentRepository, path string, docID int64, before []associationSnapshot) {
	t.Helper()
	require.Len(t, before, 1, "one original association must be present")
	require.Equal(t, before, readUnlinkAssociations(t, path, docID, docID))
	require.NoError(t, repo.Unlink(context.Background(), models.EntityTypeTask, unlinkTargetID, docID))
	require.Empty(t, readUnlinkAssociations(t, path, docID, docID))
}

func requireUnlinkError(t *testing.T, err error, prefix string, cause error) {
	t.Helper()
	require.ErrorIs(t, err, cause)
	require.NotErrorIs(t, err, sql.ErrTxDone)
	require.True(t, strings.HasPrefix(err.Error(), prefix), "unexpected operation: %v", err)
}
