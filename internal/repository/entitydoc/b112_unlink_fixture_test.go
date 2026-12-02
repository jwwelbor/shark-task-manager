package entitydoc

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func TestB112UnlinkWaitsForCanceledWriterRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		seedWriter, path := newUnlinkTestDatabase(t)
		retryRepo, docID := seedUnlinkTarget(t, seedWriter)
		before := readUnlinkAssociations(t, path, docID, docID)
		ctx, cancel := unlinkCallerContext(t)
		rollbackEntered := make(chan struct{}, 1)
		releaseRollback := make(chan struct{})
		trace := &unlinkDriverTrace{
			afterDelete: func(deleteCtx context.Context) error {
				cancel()
				return deleteCtx.Err()
			},
			beforeRollback: func() {
				rollbackEntered <- struct{}{}
				<-releaseRollback
			},
		}
		writer := sql.OpenDB(unlinkConnector{path: path, trace: trace})
		writer.SetMaxOpenConns(1)
		t.Cleanup(func() { require.NoError(t, writer.Close()) })
		repo := NewEntityDocumentRepository(dbconn.NewDB(writer))
		unlinkResult := make(chan error, 1)
		go func() { unlinkResult <- repo.Unlink(ctx, models.EntityTypeTask, unlinkTargetID, docID) }()

		synctest.Wait()
		rollbackWasHeld := len(rollbackEntered) == 1
		writerResult := make(chan error, 1)
		go func() { writerResult <- waitForUnlinkWriter(writer) }()
		synctest.Wait()
		writerWasHeld := len(writerResult) == 0
		close(releaseRollback)

		require.True(t, rollbackWasHeld, "the real DELETE must reach the held driver rollback")
		require.True(t, writerWasHeld, "cleanup continued before driver rollback completed")
		require.NoError(t, <-writerResult)
		requireUnlinkError(t, <-unlinkResult, unlinkDeleteError, context.Canceled)
		require.Equal(t, []string{"begin", "delete", "delete succeeded", "rollback", "rollback completed"}, trace.operationNames())
		assertUnlinkRollbackAndRetry(t, retryRepo, path, docID, before)
	})
}

func TestB112UnlinkSnapshotReaderPreservesFilenameAndReadOnlyMode(t *testing.T) {
	for _, name := range []string{"fixture#fragment", "fixture%20literal", "fixture#%20"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), name)
			require.NoError(t, os.Mkdir(dir, 0o700))
			path := filepath.Join(dir, "unlink.db")
			writer, err := db.InitDB(path)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, writer.Close()) })
			_, docID := seedUnlinkTarget(t, writer)
			before := queryUnlinkAssociations(t, writer, docID, docID)
			require.Len(t, before, 1)

			reader := openUnlinkSnapshotReader(t, path)
			t.Cleanup(func() { require.NoError(t, reader.Close()) })
			require.Equal(t, before, queryUnlinkAssociations(t, reader, docID, docID))
			_, err = reader.ExecContext(context.Background(), "UPDATE entity_documents SET link_type = 'unexpected'")
			var readOnlyErr *sqlite.Error
			require.ErrorAs(t, err, &readOnlyErr)
			require.Equal(t, sqlite3.SQLITE_READONLY, readOnlyErr.Code())

			repo := openTracedUnlinkRepo(t, path, &unlinkDriverTrace{})
			require.NoError(t, repo.Unlink(context.Background(), models.EntityTypeTask, unlinkTargetID, docID))
			require.Empty(t, readUnlinkAssociations(t, path, docID, docID))
		})
	}
}
