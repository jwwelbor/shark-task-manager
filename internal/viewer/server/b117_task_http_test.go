package server

import (
	"encoding/json"
	"github.com/jwwelbor/shark-task-manager/tests/b117witness"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/api"
	viewerapi "github.com/jwwelbor/shark-task-manager/internal/api/viewer"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

const b117Prerequisite = "T-E01-F01-002"

func TestB117C04TaskHTTPGetPreservesResultContract(t *testing.T) {
	for _, mode := range []string{"legacy", "gate_result_v1"} {
		t.Run(mode, func(t *testing.T) {
			fixture := newProgressCoherencyFixture(t, "active", "active", 0)
			routes := b117TaskRoutes
			if mode == "gate_result_v1" {
				const anchor = "    prompt: \"Develop {id}\""
				routes = strings.Replace(routes, anchor, anchor+b117StructuredRoutes, 1)
			}
			b117WireTaskRoutes(t, fixture, routes)
			taskID := b117SeedTaskDependency(t, fixture, "development", "completed")
			mux := b117TaskHTTPMux(fixture)
			response := b117CallTaskHTTP(mux, http.MethodGet, "/api/v1/tasks/"+b117ChildKey+"/next-status", "")
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			b117AssertTaskHTTPInfo(t, response.Body.String(), mode)
			require.Equal(t, "development", entityStatus(t, fixture.db, "tasks", taskID))
		})
	}
	b117witness.Record(t, "C04.TaskHTTPGetPreservesResultContract")
}

func b117AssertTaskHTTPInfo(t *testing.T, body, mode string) {
	t.Helper()
	var info services.NextStatusInfo
	require.NoError(t, json.Unmarshal([]byte(body), &info))
	require.Equal(t, "development", info.CurrentStatus)
	require.Equal(t, "development", info.CurrentPhase)
	require.Equal(t, mode, info.ResultContract)
	require.Equal(t, map[string]string{
		"pass": "completed", "fail": "draft", "blocked": "blocked", "on_hold": "on_hold", "verified": "completed",
	}, info.Outcomes)
	if mode == "legacy" {
		require.NotContains(t, body, "\"outcome_roles\"")
	} else {
		require.JSONEq(t, `{"pass":"success","fail":"route_rework","blocked":"blocked","on_hold":"hold","verified":"success"}`,
			b117JSON(t, info.OutcomeRoles))
	}
	require.Equal(t, []string{"completed", "draft", "blocked", "on_hold"}, info.TargetStatuses())
	for i, expected := range []string{"Archive", "Plan", "Block", "Hold"} {
		action := info.AvailableTransitions[i].OrchestratorAction
		require.NotNil(t, action)
		require.Equal(t, expected+" "+b117ChildKey, action.Instruction)
		require.Empty(t, action.Provider)
		require.Empty(t, action.Model)
		require.Empty(t, action.Effort)
	}
}

func TestB117C04TaskHTTPGetRetainsDependencyErrors(t *testing.T) {
	const path = "/api/v1/tasks/" + b117ChildKey + "/next-status"
	for _, readFailure := range []bool{false, true} {
		fixture := newProgressCoherencyFixture(t, "active", "active", 0)
		taskID := b117SeedTaskDependency(t, fixture, "todo", "todo")
		if readFailure {
			_, err := fixture.db.Exec("UPDATE tasks SET depends_on = '[' WHERE id = ?", taskID)
			require.NoError(t, err)
		}
		response := b117CallTaskHTTP(b117TaskHTTPMux(fixture), http.MethodGet, path, "")
		require.Equal(t, http.StatusInternalServerError, response.Code)
		require.JSONEq(t, `{"error":"Internal Server Error","message":"internal server error"}`, response.Body.String())
		b117AssertUnchangedProgress(t, fixture, taskID, "todo", "active", 0)
	}
	b117witness.Record(t, "C04.TaskHTTPGetRetainsDependencyErrors")
}

func TestB117C06TaskHTTPDirectTransitionsPreserveActions(t *testing.T) {
	for _, prefix := range []string{"/api/v1/tasks/", "/api/v1/viewer/tasks/"} {
		for _, prerequisiteStatus := range []string{"draft", "completed"} {
			t.Run(prefix+prerequisiteStatus, func(t *testing.T) {
				fixture := newProgressCoherencyFixture(t, "active", "active", 0)
				b117WireTaskRoutes(t, fixture, b117TaskRoutes)
				taskID := b117SeedTaskDependency(t, fixture, "draft", prerequisiteStatus)
				path := prefix + b117ChildKey + "/transition"
				response := b117CallTaskHTTP(b117TaskHTTPMux(fixture), http.MethodPost, path, `{"target_status":"development","agent":"operator"}`)
				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
				var result services.TransitionResult
				require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
				require.True(t, result.Transitioned)
				require.Equal(t, "development", result.ToStatus)
				require.Equal(t, "development", entityStatus(t, fixture.db, "tasks", taskID))
				action := result.OrchestratorAction
				require.NotNil(t, action)
				require.Equal(t, "anthropic", action.Provider)
				require.Equal(t, "sonnet", action.Model)
				require.Equal(t, "high", action.Effort)
				require.Equal(t, "Develop "+b117ChildKey, action.Instruction)
			})
		}
	}
	b117witness.Record(t, "C06.TaskHTTPDirectTransitionsPreserveActions")
}

func b117SeedTaskDependency(t *testing.T, fixture *progressCoherencyFixture, status, prerequisiteStatus string) int64 {
	t.Helper()
	taskID := insertProgressTask(t, fixture.db, fixture.featureID, status)
	_, err := fixture.db.Exec(`INSERT INTO tasks (feature_id, key, title, status, priority)
		VALUES (?, ?, 'Prerequisite', ?, 5)`, fixture.featureID, b117Prerequisite, prerequisiteStatus)
	require.NoError(t, err)
	_, err = fixture.db.Exec("UPDATE tasks SET depends_on = ? WHERE id = ?", b117JSON(t, []string{b117Prerequisite}), taskID)
	require.NoError(t, err)
	return taskID
}

func b117TaskHTTPMux(fixture *progressCoherencyFixture) *http.ServeMux {
	mux := http.NewServeMux()
	api.NewTaskHandler(fixture.services.TaskService).RegisterRoutes(mux)
	viewerapi.NewMutationHandler(fixture.services.MutationService).RegisterRoutes(mux, "/api/v1/viewer")
	return mux
}

func b117CallTaskHTTP(mux *http.ServeMux, method, path, body string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(recorder, request)
	return recorder
}

func b117JSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	require.NoError(t, err)
	return string(data)
}
