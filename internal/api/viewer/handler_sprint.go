package viewer

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/keys"
)

// SprintOverview returns the current sprint's operational bundle for the Overview subview.
// GET /api/v1/viewer/sprint/overview?key=S024 (key is optional; empty means active sprint)
func (h *ViewerHandler) SprintOverview(w http.ResponseWriter, r *http.Request) {
	rawKey := r.URL.Query().Get("key")
	key := strings.ToUpper(strings.TrimSpace(rawKey))
	if key != "" && !keys.IsSprintKey(key) {
		respondError(w, http.StatusBadRequest, "invalid sprint key: "+rawKey)
		return
	}

	result, err := h.svc.SprintOverview(r.Context(), key)
	if err != nil {
		if isNotFound(err) {
			respondError(w, http.StatusNotFound, "sprint not found: "+key)
			return
		}
		slog.Error("viewer sprint overview failed", "endpoint", "sprint_overview", "sprint_key", key, "error", err)
		respondError(w, http.StatusInternalServerError, "failed to load sprint overview")
		return
	}
	respondJSON(w, http.StatusOK, result)
}

// SprintPlan returns the planning bundle for the Plan subview.
// GET /api/v1/viewer/sprint/plan?key=S024 (key is optional; empty means active sprint)
func (h *ViewerHandler) SprintPlan(w http.ResponseWriter, r *http.Request) {
	rawKey := r.URL.Query().Get("key")
	key := strings.ToUpper(strings.TrimSpace(rawKey))
	if key != "" && !keys.IsSprintKey(key) {
		respondError(w, http.StatusBadRequest, "invalid sprint key: "+rawKey)
		return
	}

	result, err := h.svc.SprintPlan(r.Context(), key)
	if err != nil {
		if isNotFound(err) {
			respondError(w, http.StatusNotFound, "sprint not found: "+key)
			return
		}
		slog.Error("viewer sprint plan failed", "endpoint", "sprint_plan", "sprint_key", key, "error", err)
		respondError(w, http.StatusInternalServerError, "failed to load sprint plan")
		return
	}
	respondJSON(w, http.StatusOK, result)
}

// SprintReport returns the reporting bundle for the Report subview.
// GET /api/v1/viewer/sprint/report?key=S024 (key is optional; empty means active sprint)
func (h *ViewerHandler) SprintReport(w http.ResponseWriter, r *http.Request) {
	rawKey := r.URL.Query().Get("key")
	key := strings.ToUpper(strings.TrimSpace(rawKey))
	if key != "" && !keys.IsSprintKey(key) {
		respondError(w, http.StatusBadRequest, "invalid sprint key: "+rawKey)
		return
	}

	result, err := h.svc.SprintReport(r.Context(), key)
	if err != nil {
		if isNotFound(err) {
			respondError(w, http.StatusNotFound, "sprint not found: "+key)
			return
		}
		slog.Error("viewer sprint report failed", "endpoint", "sprint_report", "sprint_key", key, "error", err)
		respondError(w, http.StatusInternalServerError, "failed to load sprint report")
		return
	}
	respondJSON(w, http.StatusOK, result)
}
