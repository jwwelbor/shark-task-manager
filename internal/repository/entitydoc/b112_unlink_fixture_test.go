package entitydoc

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
	"modernc.org/sqlite/vfs"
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
		requireUnlinkError(t, <-unlinkResult, context.Canceled, unlinkDeletePrefix+context.Canceled.Error())
		require.Equal(t, []string{"begin", "delete", "delete succeeded", "rollback", "rollback completed"}, trace.operationNames())
		assertUnlinkRollbackAndRetry(t, retryRepo, path, docID, before)
	})
}

func TestB112UnlinkWriterWaitRequiresSingleConnection(t *testing.T) {
	writer, _ := newUnlinkTestDatabase(t)
	writer.SetMaxOpenConns(2)
	require.ErrorIs(t, waitForUnlinkWriter(writer), ErrUnlinkWriterPoolLimit)
}

func TestB112UnlinkSnapshotReaderPreservesFilenameAndReadOnlyMode(t *testing.T) {
	for _, name := range []string{"fixture#fragment", "fixture%20literal", "fixture#%20", "fixture literal.db", "fixture?query.db"} {
		t.Run(name, func(t *testing.T) {
			truncated, _, hasQueryDelimiter := strings.Cut(name, "?")
			if hasQueryDelimiter && runtime.GOOS == "windows" {
				t.Skip("Windows filenames cannot contain a question mark")
			}
			dir := t.TempDir()
			path := filepath.Join(dir, name)
			if hasQueryDelimiter {
				t.Cleanup(func() { require.NoFileExists(t, filepath.Join(dir, truncated)) })
			}
			assertUnlinkFixtureDatabaseIdentity(t, path)
		})
	}
}

func assertUnlinkFixtureDatabaseIdentity(t *testing.T, path string) {
	t.Helper()
	writer := openUnlinkTestDatabase(t, path)
	require.FileExists(t, path)
	_, docID := seedUnlinkTarget(t, writer)
	before := queryUnlinkAssociations(t, writer, docID, docID)
	require.Len(t, before, 1)

	reader := openUnlinkSnapshotReader(t, path)
	t.Cleanup(func() { require.NoError(t, reader.Close()) })
	require.Equal(t, before, queryUnlinkAssociations(t, reader, docID, docID))
	_, err := reader.ExecContext(context.Background(), "UPDATE entity_documents SET link_type = 'unexpected'")
	var readOnlyErr *sqlite.Error
	require.ErrorAs(t, err, &readOnlyErr)
	require.Equal(t, sqlite3.SQLITE_READONLY, readOnlyErr.Code())

	trace := &unlinkDriverTrace{}
	repo := openTracedUnlinkRepo(t, path, trace)
	require.NoError(t, repo.Unlink(context.Background(), models.EntityTypeTask, unlinkTargetID, docID))
	require.Equal(t, []string{"begin", "delete", "delete succeeded", "verify", "commit"}, trace.operationNames())
	require.Empty(t, readUnlinkAssociations(t, path, docID, docID))
}

func TestB112UnlinkSQLiteURIPreservesWindowsFilename(t *testing.T) {
	for _, tc := range []struct{ name, path string }{
		{"extended local", `\\?\C:\Temp\fixture#%20.db`},
		{"UNC", `\\buildhost\scratch\fixture#%20.db`},
		{"extended UNC", `\\?\UNC\buildhost\scratch\fixture#%20.db`},
		{"UNC with slashes", "//buildhost/scratch/fixture#%20.db"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := &unlinkFilenameProbe{}
			vfsName, handle, err := vfs.New(probe)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, handle.Close()) })

			// Exercise SQLite's URI parser without touching the named volume.
			reader, err := sql.Open("sqlite", unlinkTestFileURI(tc.path)+"?mode=ro&vfs="+vfsName)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, reader.Close()) })
			err = reader.Ping()
			require.Equal(t, tc.path, probe.path, "filename passed through to SQLite's file opener: %v", err)
			var openErr *sqlite.Error
			require.ErrorAs(t, err, &openErr)
			require.Equal(t, sqlite3.SQLITE_CANTOPEN, openErr.Code())
		})
	}
}

type unlinkFilenameProbe struct {
	path string
}

func (p *unlinkFilenameProbe) Open(path string) (fs.File, error) {
	p.path = path
	return nil, fs.ErrNotExist
}
