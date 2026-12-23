package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/tests/b117witness"
	"github.com/stretchr/testify/require"
)

const (
	b117TransitionPath = "/api/v1/tasks/T-E01-F01-001/transition"
	b117GuardedBody    = `{"target_status":"completed","guard_advance":true,"session_id":"session-1","from_status":"todo","outcome":"pass"}`
	b117ReopenBody     = `{"target_status":"todo","force":true,"reason":"reopen for replay"}`
)

// b117GuardedReplayFixture completes a task through a guarded advance and reopens it,
// so the next guarded call carries a current source but an already consumed tuple.
func b117GuardedReplayFixture(t *testing.T, allowRepeat bool) (*progressCoherencyFixture, *http.ServeMux, int64) {
	t.Helper()
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	if allowRepeat {
		var projectConfig map[string]any
		require.NoError(t, json.Unmarshal([]byte(progressCoherencyWorkflow), &projectConfig))
		projectConfig["advance_guard"] = map[string]any{"enabled": true, "mode": "session_from_status", "allow_repeat_with_force": true}
		data, err := json.Marshal(projectConfig)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(fixture.projectRoot, ".sharkconfig.json"), data, 0o600))
		config.ClearWorkflowCache()
		fixture.services = WireServices(fixture.db, fixture.projectRoot)
	}
	taskID := insertProgressTask(t, fixture.db, fixture.featureID, "todo")
	mux := b117TaskHTTPMux(fixture)
	first := b117CallTaskHTTP(mux, http.MethodPost, b117TransitionPath, b117GuardedBody)
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	require.Equal(t, 1, rowCount(t, fixture.db, "advance_guard_consumptions", "session_id = 'session-1'"))
	reopen := b117CallTaskHTTP(mux, http.MethodPost, b117TransitionPath, b117ReopenBody)
	require.Equal(t, http.StatusOK, reopen.Code, reopen.Body.String())
	require.Equal(t, "todo", entityStatus(t, fixture.db, "tasks", taskID))
	return fixture, mux, taskID
}

func b117CaptureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &logs
}

func TestB117C05TaskHTTPGuardedReplayIsRejected(t *testing.T) {
	fixture, mux, taskID := b117GuardedReplayFixture(t, false)
	histories := rowCount(t, fixture.db, "entity_history", "entity_type = 'task' AND entity_id = ?", taskID)
	logs := b117CaptureLogs(t)

	replay := b117CallTaskHTTP(mux, http.MethodPost, b117TransitionPath, b117GuardedBody)
	require.GreaterOrEqual(t, replay.Code, 400, replay.Body.String())
	require.Contains(t, logs.String(), services.ErrAdvanceGuardRepeatRejected.Error())
	require.Equal(t, "todo", entityStatus(t, fixture.db, "tasks", taskID))
	require.Equal(t, 1, rowCount(t, fixture.db, "advance_guard_consumptions", "session_id = 'session-1'"))
	require.Equal(t, histories, rowCount(t, fixture.db, "entity_history", "entity_type = 'task' AND entity_id = ?", taskID))
	b117witness.Record(t, "C05.http-guarded-replay-rejected")

	// A stale source toward another target is a different, earlier rejection.
	stale := `{"target_status":"completed","guard_advance":true,"session_id":"session-2","from_status":"completed","outcome":"pass","reason":"stale"}`
	logs.Reset()
	require.GreaterOrEqual(t, b117CallTaskHTTP(mux, http.MethodPost, b117TransitionPath, stale).Code, 400)
	require.Contains(t, logs.String(), services.ErrAdvanceGuardStaleFromStatus.Error())
	b117witness.Record(t, "C05.http-guarded-stale-source-rejected")
}

func TestB117C05TaskHTTPForceRepeatNeedsConfigAndReason(t *testing.T) {
	repeat := `{"target_status":"completed","guard_advance":true,"force_repeat":true,"session_id":"session-1","from_status":"todo","outcome":"pass","reason":"operator replay"}`
	noReason := `{"target_status":"completed","guard_advance":true,"force_repeat":true,"session_id":"session-1","from_status":"todo","outcome":"pass"}`

	t.Run("disabled by config", func(t *testing.T) {
		fixture, mux, taskID := b117GuardedReplayFixture(t, false)
		logs := b117CaptureLogs(t)
		require.GreaterOrEqual(t, b117CallTaskHTTP(mux, http.MethodPost, b117TransitionPath, repeat).Code, 400)
		require.Contains(t, logs.String(), services.ErrAdvanceGuardForceRepeatNotAllowed.Error())
		require.Equal(t, "todo", entityStatus(t, fixture.db, "tasks", taskID))
	})
	t.Run("enabled requires a reason", func(t *testing.T) {
		fixture, mux, taskID := b117GuardedReplayFixture(t, true)
		logs := b117CaptureLogs(t)
		require.GreaterOrEqual(t, b117CallTaskHTTP(mux, http.MethodPost, b117TransitionPath, noReason).Code, 400)
		require.Contains(t, logs.String(), services.ErrAdvanceGuardForceRepeatReasonRequired.Error())
		require.Equal(t, "todo", entityStatus(t, fixture.db, "tasks", taskID))
	})
	t.Run("enabled with reason replays and records the reason", func(t *testing.T) {
		fixture, mux, taskID := b117GuardedReplayFixture(t, true)
		response := b117CallTaskHTTP(mux, http.MethodPost, b117TransitionPath, repeat)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		require.Equal(t, "completed", entityStatus(t, fixture.db, "tasks", taskID))
		require.Equal(t, 1, rowCount(t, fixture.db, "advance_guard_consumptions", "session_id = 'session-1'"))
		require.Equal(t, 1, rowCount(t, fixture.db, "entity_history",
			"entity_type = 'task' AND entity_id = ? AND to_status = 'completed' AND forced = 0 AND notes = 'operator replay'", taskID))
	})
	b117witness.Record(t, "C05.http-force-repeat-config-and-reason")
}

func TestB117C05TaskHTTPForceReasonPersists(t *testing.T) {
	fixture := newProgressCoherencyFixture(t, "active", "active", 0)
	taskID := insertProgressTask(t, fixture.db, fixture.featureID, "todo")
	mux := b117TaskHTTPMux(fixture)
	body := `{"target_status":"completed","force":true,"reason":"operator override"}`

	response := b117CallTaskHTTP(mux, http.MethodPost, b117TransitionPath, body)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Equal(t, "completed", entityStatus(t, fixture.db, "tasks", taskID))
	require.Equal(t, 1, rowCount(t, fixture.db, "entity_history",
		"entity_type = 'task' AND entity_id = ? AND forced = 1 AND notes = 'operator override'", taskID))
	require.Equal(t, 1, rowCount(t, fixture.db, "entity_notes",
		"entity_type = 'task' AND entity_id = ? AND note_type = 'rejection' AND content = 'operator override'", taskID))
	b117witness.Record(t, "C05.http-force-reason-persists")
}
