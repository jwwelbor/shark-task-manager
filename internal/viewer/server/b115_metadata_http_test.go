package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestB115MetadataHTTPPreservesHoldProjection(t *testing.T) {
	for _, viewer := range []bool{false, true} {
		for _, held := range []bool{false, true} {
			t.Run(fmt.Sprintf("viewer=%t/held=%t", viewer, held), func(t *testing.T) { b115CheckMetadataHTTP(t, viewer, held) })
		}
	}
}
func b115CheckMetadataHTTP(t *testing.T, viewer, held bool) {
	t.Helper()
	f := newProgressCoherencyFixture(t, "active", "active", 0)
	status := "todo"
	if held {
		status = "blocked"
	}
	id := insertProgressTask(t, f.db, f.featureID, status)
	if held {
		_, err := f.db.Exec(`UPDATE tasks SET blocked_reason='Auto-blocked: test', blocked_at='2026-01-02 03:04:05' WHERE id=?`, id)
		require.NoError(t, err)
	}
	_, err := f.db.Exec(`UPDATE tasks SET size=5 WHERE id=?`, id)
	require.NoError(t, err)
	mux := b117TaskHTTPMux(f)
	path := "/api/v1/tasks/T-E01-F01-001"
	if viewer {
		path = "/api/v1/viewer/tasks/T-E01-F01-001"
	}
	rec := b117CallTaskHTTP(mux, http.MethodPatch, path, `{"title":"updated"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &raw))
	var result models.Task
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.Equal(t, "updated", result.Title)
	require.Equal(t, models.TaskStatus(status), result.Status)
	require.Equal(t, held, result.BlockedAt.Valid)
	if held {
		require.NotNil(t, result.BlockedReason)
		require.Equal(t, "Auto-blocked: test", *result.BlockedReason)
		require.Equal(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), result.BlockedAt.Time)
		require.Contains(t, raw, "blocked_reason")
	} else {
		require.Nil(t, result.BlockedReason)
		require.NotContains(t, raw, "blocked_reason")
		require.True(t, result.BlockedAt.Time.IsZero())
	}
	require.Contains(t, raw, "blocked_at")
	var size int
	require.NoError(t, f.db.QueryRow(`SELECT size FROM tasks WHERE id=?`, id).Scan(&size))
	require.Equal(t, 5, size)
	if viewer {
		b115CheckViewerTaskSize(t, f, mux, path, id)
	}
}
func b115CheckViewerTaskSize(t *testing.T, f *progressCoherencyFixture, mux *http.ServeMux, path string, id int64) {
	t.Helper()
	rec := b117CallTaskHTTP(mux, http.MethodPatch, path, `{"size":3}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var size int
	require.NoError(t, f.db.QueryRow(`SELECT size FROM tasks WHERE id=?`, id).Scan(&size))
	require.Equal(t, 3, size)
	rec = b117CallTaskHTTP(mux, http.MethodPatch, path, `{"clear_size":true}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var isNull bool
	require.NoError(t, f.db.QueryRow(`SELECT size IS NULL FROM tasks WHERE id=?`, id).Scan(&isNull))
	require.True(t, isNull)
	rec = b117CallTaskHTTP(mux, http.MethodPatch, path, `{"size":5}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NoError(t, f.db.QueryRow(`SELECT size FROM tasks WHERE id=?`, id).Scan(&size))
	require.Equal(t, 5, size)
}
