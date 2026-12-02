package entitydoc

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

var (
	b078CancelUnlinkContextMu sync.Mutex //nolint:gochecknoglobals // Test-only SQLite callback state for deterministic unlink cancellation.
	b078CancelUnlinkContext   context.CancelFunc
	b078RegisterCancelFunc    sync.Once
	b078RegisterCancelErr     error
	ErrUnlinkWriterPoolLimit  = errors.New("expected one SQLite writer connection")
)

func TestEntityDocumentRepoUnlinkRejectsIgnoredDeleteAndPreservesSiblings(t *testing.T) {
	assertB078RetainedUnlinkFailsAndRetryPreservesSiblings(t, "b078_retain_ignored_delete", 99991,
		"CREATE TRIGGER %s BEFORE DELETE ON entity_documents WHEN OLD.entity_type = 'task' AND OLD.entity_id = %d AND OLD.document_id = %d BEGIN SELECT RAISE(IGNORE); END")
}

func TestEntityDocumentRepoUnlinkRejectsRestoredDeleteAndPreservesSiblings(t *testing.T) {
	assertB078RetainedUnlinkFailsAndRetryPreservesSiblings(t, "b078_retain_restored_delete", 99981,
		"CREATE TRIGGER %s AFTER DELETE ON entity_documents WHEN OLD.entity_type = 'task' AND OLD.entity_id = %d AND OLD.document_id = %d BEGIN INSERT INTO entity_documents (entity_type, entity_id, document_id, link_type, created_at) VALUES (OLD.entity_type, OLD.entity_id, OLD.document_id, OLD.link_type, OLD.created_at); END")
}

func assertB078RetainedUnlinkFailsAndRetryPreservesSiblings(t *testing.T, triggerName string, entityID int64, triggerSQL string) {
	t.Helper()
	ctx := context.Background()
	database, path := newUnlinkTestDatabase(t)
	db := dbconn.NewDB(database)
	repo := NewEntityDocumentRepository(db)
	otherEntityID := entityID - 10
	targetDocID := createTestDocument(t, ctx, db, "B078-retained", "docs/b078-retained.md")
	siblingDocID := createTestDocument(t, ctx, db, "B078-sibling", "docs/b078-sibling.md")
	require.NoError(t, repo.Link(ctx, models.EntityTypeTask, entityID, targetDocID, "target"))
	require.NoError(t, repo.Link(ctx, models.EntityTypeBug, entityID, targetDocID, "other-type"))
	require.NoError(t, repo.Link(ctx, models.EntityTypeTask, otherEntityID, targetDocID, "other-parent"))
	require.NoError(t, repo.Link(ctx, models.EntityTypeTask, entityID, siblingDocID, "other-document"))

	before := readUnlinkAssociations(t, path, targetDocID, siblingDocID)
	_, err := database.ExecContext(ctx, fmt.Sprintf(triggerSQL, triggerName, entityID, targetDocID))
	require.NoError(t, err)
	trace := &unlinkDriverTrace{}
	tracedRepo := openTracedUnlinkRepo(t, path, trace)
	err = tracedRepo.Unlink(ctx, models.EntityTypeTask, entityID, targetDocID)
	require.EqualError(t, err, fmt.Sprintf("entity association remains after delete (type=task, entity_id=%d, document_id=%d)", entityID, targetDocID))
	require.Equal(t, []string{"begin", "delete", "delete succeeded", "verify", "rollback", "rollback completed"}, trace.operationNames())
	require.Equal(t, before, readUnlinkAssociations(t, path, targetDocID, siblingDocID))
	requireB078ExecNoError(t, database, "DROP TRIGGER "+triggerName)

	require.NoError(t, repo.Unlink(ctx, models.EntityTypeTask, entityID, targetDocID))
	after := readUnlinkAssociations(t, path, targetDocID, siblingDocID)
	require.Len(t, after, 3)
	require.Equal(t, b078AssociationsWithoutTarget(before, entityID, targetDocID), after)
	// A direct repository retry still verifies absence and remains idempotent.
	require.NoError(t, repo.Unlink(ctx, models.EntityTypeTask, entityID, targetDocID))
	require.Equal(t, after, readUnlinkAssociations(t, path, targetDocID, siblingDocID))
}

func b078AssociationsWithoutTarget(associations []associationSnapshot, entityID, documentID int64) []associationSnapshot {
	var survivors []associationSnapshot
	for _, association := range associations {
		if association.entityType == string(models.EntityTypeTask) && association.entityID == entityID && association.documentID == documentID {
			continue
		}
		survivors = append(survivors, association)
	}
	return survivors
}

func TestEntityDocumentRepoUnlinkValidatesBeforeOpeningTransaction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b078-validation.db")
	database, err := db.InitDB(unlinkTestFileURI(path))
	require.NoError(t, err, "initialize isolated database")
	require.NoError(t, database.Close(), "close isolated database")
	repo := NewEntityDocumentRepository(dbconn.NewDB(database))

	for _, testCase := range []struct {
		name       string
		entityType models.EntityType
		entityID   int64
		wantError  string
	}{
		{name: "type before identifier", entityType: "project", entityID: 0, wantError: `invalid entity type: "project"`},
		{name: "zero identifier", entityType: models.EntityTypeTask, entityID: 0, wantError: "entity_id must be positive, got 0"},
		{name: "negative identifier", entityType: models.EntityTypeTask, entityID: -1, wantError: "entity_id must be positive, got -1"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			err := repo.Unlink(context.Background(), testCase.entityType, testCase.entityID, 563)
			require.EqualError(t, err, testCase.wantError)
		})
	}
	require.ErrorContains(t, repo.Unlink(context.Background(), models.EntityTypeTask, 452, 563), "association removal transaction")
}

func TestEntityDocumentRepoUnlinkHonorsCancelledCallerContext(t *testing.T) {
	writer, path := newUnlinkTestDatabase(t)
	repo, docID := seedUnlinkTarget(t, writer)
	before := readUnlinkAssociations(t, path, docID, docID)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := repo.Unlink(ctx, models.EntityTypeTask, unlinkTargetID, docID)
	requireUnlinkError(t, err, context.Canceled, unlinkBeginPrefix+context.Canceled.Error())
	assertUnlinkRollbackAndRetry(t, repo, path, docID, before)
}

func TestEntityDocumentRepoUnlinkCancellationDuringDeleteRollsBack(t *testing.T) {
	registerB078CancelUnlinkFunction(t)
	writer, path := newUnlinkTestDatabase(t)
	writer.SetMaxOpenConns(1)
	repo, docID := seedUnlinkTarget(t, writer)
	before := readUnlinkAssociations(t, path, docID, docID)
	require.Len(t, before, 1, "one original association must be present")

	ctx, cancel := context.WithCancel(context.Background())
	callbackFired := false
	b078CancelUnlinkContextMu.Lock()
	b078CancelUnlinkContext = func() {
		callbackFired = true
		cancel()
	}
	b078CancelUnlinkContextMu.Unlock()
	t.Cleanup(func() {
		b078CancelUnlinkContextMu.Lock()
		b078CancelUnlinkContext = nil
		b078CancelUnlinkContextMu.Unlock()
		cancel()
	})

	requireB078ExecNoError(t, writer, `CREATE TRIGGER b078_cancel_during_delete
		AFTER DELETE ON entity_documents
		WHEN OLD.entity_type = 'task' AND OLD.entity_id = 4582
		BEGIN SELECT b078_cancel_unlink_context(); END`)
	err := repo.Unlink(ctx, models.EntityTypeTask, unlinkTargetID, docID)
	require.True(t, callbackFired, "SQLite DELETE must invoke the cancellation callback")
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	require.ErrorIs(t, err, context.Canceled)
	require.NotErrorIs(t, err, sql.ErrTxDone)
	require.Contains(t, []string{unlinkDeletePrefix + context.Canceled.Error(), unlinkVerifyPrefix + context.Canceled.Error()}, err.Error())

	require.NoError(t, waitForUnlinkWriter(writer))
	require.Equal(t, before, readUnlinkAssociations(t, path, docID, docID))
	requireB078ExecNoError(t, writer, "DROP TRIGGER b078_cancel_during_delete")
	require.NoError(t, repo.Unlink(context.Background(), models.EntityTypeTask, unlinkTargetID, docID))
	require.Empty(t, readUnlinkAssociations(t, path, docID, docID))
	t.Logf("validated cancellation, rollback state and retry: %v", err)
}

func waitForUnlinkWriter(writer *sql.DB) error {
	// A canceled transaction can return before database/sql finishes rollback.
	// Acquiring the fixture's only writer waits for that connection to return.
	if limit := writer.Stats().MaxOpenConnections; limit != 1 {
		return fmt.Errorf("%w, got pool limit %d", ErrUnlinkWriterPoolLimit, limit)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := writer.Conn(ctx)
	if err != nil {
		return fmt.Errorf("wait for SQLite writer release: %w", err)
	}
	return conn.Close()
}

func TestEntityDocumentRepoUnlinkCommitFailureRollsBackAssociation(t *testing.T) {
	database, path := newUnlinkTestDatabase(t)
	ctx := context.Background()
	databaseConn := dbconn.NewDB(database)
	repo := NewEntityDocumentRepository(databaseConn)
	const entityID int64 = 4583
	const triggerName = "b078_fail_unlink_commit"
	docID := createTestDocument(t, ctx, databaseConn, "B078 commit failure", "docs/b078-commit-failure.md")
	require.NoError(t, repo.Link(ctx, models.EntityTypeTask, entityID, docID, "specification"))
	before := readUnlinkAssociations(t, path, docID, docID)
	_, err := database.ExecContext(ctx, "CREATE TABLE b078_commit_parent (id INTEGER PRIMARY KEY)")
	require.NoError(t, err)
	_, err = database.ExecContext(ctx, `CREATE TABLE b078_commit_violation (
		parent_id INTEGER NOT NULL REFERENCES b078_commit_parent(id) DEFERRABLE INITIALLY DEFERRED
	)`)
	require.NoError(t, err)
	_, err = database.ExecContext(ctx, `CREATE TRIGGER b078_fail_unlink_commit
		AFTER DELETE ON entity_documents
		WHEN OLD.entity_type = 'task' AND OLD.entity_id = 4583
		BEGIN INSERT INTO b078_commit_violation(parent_id) VALUES (999); END`)
	require.NoError(t, err)

	trace := &unlinkDriverTrace{}
	err = openTracedUnlinkRepo(t, path, trace).Unlink(ctx, models.EntityTypeTask, entityID, docID)
	var cause *sqlite.Error
	require.ErrorAs(t, err, &cause)
	requireUnlinkError(t, err, cause, unlinkCommitPrefix+cause.Error())
	require.Equal(t, sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY, cause.Code())
	require.Equal(t, []string{"begin", "delete", "delete succeeded", "verify", "commit"}, trace.operationNames())
	require.Equal(t, before, readUnlinkAssociations(t, path, docID, docID))
	var violations int
	require.NoError(t, database.QueryRowContext(ctx, "SELECT COUNT(*) FROM b078_commit_violation").Scan(&violations))
	require.Zero(t, violations)

	_, err = database.ExecContext(ctx, "DROP TRIGGER "+triggerName)
	require.NoError(t, err)
	require.NoError(t, repo.Unlink(ctx, models.EntityTypeTask, entityID, docID))
	require.Empty(t, readUnlinkAssociations(t, path, docID, docID))
}

func registerB078CancelUnlinkFunction(t *testing.T) {
	t.Helper()
	b078RegisterCancelFunc.Do(func() {
		b078RegisterCancelErr = sqlite.RegisterScalarFunction("b078_cancel_unlink_context", 0,
			func(_ *sqlite.FunctionContext, _ []driver.Value) (driver.Value, error) {
				b078CancelUnlinkContextMu.Lock()
				cancel := b078CancelUnlinkContext
				b078CancelUnlinkContextMu.Unlock()
				if cancel != nil {
					cancel()
				}
				return int64(0), nil
			})
	})
	require.NoError(t, b078RegisterCancelErr)
}

type associationSnapshot struct {
	id         int64
	entityType string
	entityID   int64
	documentID int64
	linkType   string
	createdAt  string
}

func newUnlinkTestDatabase(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "unlink.db")
	return openUnlinkTestDatabase(t, path), path
}

func openUnlinkTestDatabase(t *testing.T, path string) *sql.DB {
	t.Helper()
	writer, err := db.InitDB(unlinkTestFileURI(path))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, writer.Close()) })
	return writer
}

func unlinkTestFileURI(path string) string {
	// SQLite checks for a URI authority before decoding the filename.
	// Escape the whole path to preserve UNC prefixes and native separators.
	return "file:" + url.PathEscape(path)
}

func readUnlinkAssociations(t *testing.T, path string, docID, siblingDocID int64) []associationSnapshot {
	t.Helper()
	// Open a distinct SQLite connection for each read of committed state.
	reader := openUnlinkSnapshotReader(t, path)
	defer func() { require.NoError(t, reader.Close()) }()
	return queryUnlinkAssociations(t, reader, docID, siblingDocID)
}

func openUnlinkSnapshotReader(t *testing.T, path string) *sql.DB {
	t.Helper()
	reader, err := sql.Open("sqlite", unlinkTestFileURI(path)+"?mode=ro")
	require.NoError(t, err)
	return reader
}

func queryUnlinkAssociations(t *testing.T, database *sql.DB, docID, siblingDocID int64) []associationSnapshot {
	t.Helper()
	rows, err := database.QueryContext(context.Background(), `
		SELECT id, entity_type, entity_id, document_id, link_type, created_at
		FROM entity_documents WHERE document_id IN (?, ?) ORDER BY entity_type, entity_id, document_id`, docID, siblingDocID)
	require.NoError(t, err)
	defer rows.Close()
	var got []associationSnapshot
	for rows.Next() {
		var item associationSnapshot
		require.NoError(t, rows.Scan(&item.id, &item.entityType, &item.entityID, &item.documentID, &item.linkType, &item.createdAt))
		got = append(got, item)
	}
	require.NoError(t, rows.Err())
	return got
}

func requireB078ExecNoError(t *testing.T, database *sql.DB, statement string, args ...any) {
	t.Helper()
	_, err := database.ExecContext(context.Background(), statement, args...)
	require.NoError(t, err)
}
