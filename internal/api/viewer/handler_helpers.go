package viewer

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/api"
	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// ----- helpers -----

const maxOffset = 1<<31 - 1 // max int32, used as ceiling for offset clamping

// validateAndNormalizeAnyKey normalizes key to uppercase and validates it against
// all known entity key formats. Returns the normalized key or an error if the format
// is unrecognized.
func validateAndNormalizeAnyKey(rawKey string) (string, error) {
	upper := strings.ToUpper(strings.TrimSpace(rawKey))
	if upper == "" {
		return "", errors.New("empty key")
	}
	// Order matters: check short task keys before feature keys (strict prefix overlap).
	switch {
	case keys.IsShortTaskKey(upper), keys.IsTaskKey(upper):
		return upper, nil
	case keys.IsFeatureKey(upper):
		return upper, nil
	case keys.IsEpicKey(upper):
		return upper, nil
	case keys.IsBugKey(upper):
		return upper, nil
	case keys.IsChangeCardKey(upper):
		return upper, nil
	case keys.IsTechDebtKey(upper):
		return upper, nil
	case keys.IsIdeaKey(upper):
		return upper, nil
	case keys.NewKeyService().DetectEntityType(upper) == keys.EntityTypeQuestion:
		return upper, nil
	}
	return "", errors.New("unrecognized entity key format")
}

// parseIntClamp parses s as an integer. If s is empty or unparseable, defaultVal
// is returned. The result is clamped to [minVal, maxVal].
// Callers that need to distinguish "invalid format" from "out of range" should
// parse separately with strconv.Atoi before calling this.
func parseIntClamp(s string, defaultVal, minVal, maxVal int) int {
	if s == "" {
		return defaultVal
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return defaultVal
	}
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

// isNotFound reports whether err indicates a missing entity.
// The codebase uses "not found" suffix as the conventional signal.
func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "not found")
}

// respondJSON writes a JSON response. Delegates to the shared api package helper
// via a local wrapper to avoid importing internal/api from a sub-package.
func respondJSON(w http.ResponseWriter, statusCode int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	if data != nil {
		if err := json.NewEncoder(w).Encode(data); err != nil {
			slog.Error("failed to encode viewer JSON response", "error", err)
		}
	}
}

// respondError writes a JSON error response using the shared api.ErrorResponse shape.
func respondError(w http.ResponseWriter, statusCode int, message string) {
	resp := api.ErrorResponse{
		Error:   http.StatusText(statusCode),
		Message: message,
	}
	respondJSON(w, statusCode, resp)
}

// Tags returns the full tag vocabulary for the viewer filter UI.
// GET /api/v1/viewer/tags
// (REQ-F-001, REQ-F-002)
func (h *ViewerHandler) Tags(w http.ResponseWriter, r *http.Request) {
	result, err := h.svc.Tags(r.Context())
	if err != nil {
		slog.Error("viewer tags failed", "endpoint", "tags", "error", err)
		respondError(w, http.StatusInternalServerError, "failed to load tags")
		return
	}
	respondJSON(w, http.StatusOK, result)
}

// parseTagsQuery extracts, trims, and de-empties the repeated ?tag= values.
// Case normalization is intentionally deferred to the service layer (REQ-NF-005).
func parseTagsQuery(r *http.Request) []string {
	raw := r.URL.Query()["tag"]
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		v = strings.TrimSpace(v)
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// tagErrorResponse is the JSON shape returned on 400 for unregistered tag names.
// Defined locally to keep api.ErrorResponse free of tag-specific fields (spec §2.3.6).
type tagErrorResponse struct {
	Error            string   `json:"error"`
	Message          string   `json:"message"`
	UnregisteredTags []string `json:"unregistered_tags,omitempty"`
}

// respondUnregisteredTagError writes a 400 response with the unregistered_tags array.
// (REQ-F-011, REQ-F-012, spec §2.3.6)
func respondUnregisteredTagError(w http.ResponseWriter, err *services.UnregisteredTagError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	resp := tagErrorResponse{
		Error:            "Bad Request",
		Message:          err.Error(),
		UnregisteredTags: []string{err.Name},
	}
	if encErr := json.NewEncoder(w).Encode(resp); encErr != nil {
		slog.Error("failed to encode unregistered tag error response", "error", encErr)
	}
}
