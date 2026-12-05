package viewer

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// handleMutationServiceError maps a mutation service error to a viewer response.
func handleMutationServiceError(w http.ResponseWriter, entityLabel string, err error) {
	var rejected *services.TransitionRejectedError
	if errors.As(err, &rejected) {
		respondError(w, http.StatusUnprocessableEntity, rejected.ClientMessage)
		return
	}
	if isNotFound(err) {
		respondError(w, http.StatusNotFound, err.Error())
		return
	}
	if isConflict(err) {
		respondError(w, http.StatusConflict, err.Error())
		return
	}

	slog.Error("viewer mutation failed", "entity", entityLabel, "error", err)
	respondError(w, http.StatusInternalServerError, "mutation failed")
}

func isConflict(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "duplicate") ||
		strings.Contains(lower, "cycle") ||
		strings.Contains(lower, "self") ||
		strings.Contains(lower, "already exists") ||
		strings.Contains(lower, "conflict")
}
