package server

import (
	"bytes"
	"github.com/jwwelbor/shark-task-manager/tests/b117witness"
	"log/slog"
	"net/http"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

const b117GuardedBody = `{"target_status":"completed","guard_advance":true,"session_id":"session-1","from_status":"todo","outcome":"pass"}`

func TestB117C05TaskHTTPGuardedReplayIsRejected(t *testing.T) {
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	taskID := insertProgressTask(t, fixture.db, fixture.featureID, "todo")
	mux := b117TaskHTTPMux(fixture)
	path := "/api/v1/tasks/T-E01-F01-001/transition"

	first := b117CallTaskHTTP(mux, http.MethodPost, path, b117GuardedBody)
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	require.Equal(t, "completed", entityStatus(t, fixture.db, "tasks", taskID))
	require.Equal(t, 1, rowCount(t, fixture.db, "advance_guard_consumptions", "session_id = 'session-1'"))
	histories := rowCount(t, fixture.db, "task_history", "task_id = ?", taskID)

	// Same-target replay is an unchanged no-op; a stale-source replay toward another target is rejected.
	noop := b117CallTaskHTTP(mux, http.MethodPost, path, b117GuardedBody)
	require.Equal(t, http.StatusOK, noop.Code, noop.Body.String())
	require.Contains(t, noop.Body.String(), `"transitioned":false`)
	stale := `{"target_status":"todo","guard_advance":true,"session_id":"session-2","from_status":"todo","outcome":"pass","reason":"replay"}`
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	replay := b117CallTaskHTTP(mux, http.MethodPost, path, stale)
	require.GreaterOrEqual(t, replay.Code, 400, replay.Body.String())
	require.Contains(t, logs.String(), services.ErrAdvanceGuardStaleFromStatus.Error())
	require.Equal(t, "completed", entityStatus(t, fixture.db, "tasks", taskID))
	require.Equal(t, 1, rowCount(t, fixture.db, "advance_guard_consumptions", "session_id = 'session-1'"))
	require.Equal(t, histories, rowCount(t, fixture.db, "task_history", "task_id = ?", taskID))
	b117witness.Record(t, "C05.TaskHTTPGuardedReplayIsRejected")
}

func TestB117C05TaskHTTPForceReasonPersists(t *testing.T) {
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	taskID := insertProgressTask(t, fixture.db, fixture.featureID, "todo")
	mux := b117TaskHTTPMux(fixture)
	body := `{"target_status":"completed","force":true,"reason":"operator override"}`

	response := b117CallTaskHTTP(mux, http.MethodPost, "/api/v1/tasks/T-E01-F01-001/transition", body)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Equal(t, "completed", entityStatus(t, fixture.db, "tasks", taskID))
	require.Equal(t, 1, rowCount(t, fixture.db, "entity_history",
		"entity_type = 'task' AND entity_id = ? AND forced = 1 AND (notes = 'operator override' OR rejection_reason = 'operator override')", taskID))
	require.Equal(t, 1, rowCount(t, fixture.db, "entity_notes",
		"entity_type = 'task' AND entity_id = ? AND note_type = 'rejection' AND content = 'operator override'", taskID))
	b117witness.Record(t, "C05.TaskHTTPForceReasonPersists")
}
