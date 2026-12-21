// Package api provides HTTP handlers for the Shark Task Manager REST API.
// Handlers are thin wrappers: parse HTTP request → call service → format response.
// All business logic lives in the service layer.
package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// ErrorResponse is the standard JSON error response body.
type ErrorResponse struct {
	Error   string   `json:"error"`
	Message string   `json:"message"`
	Details []string `json:"details,omitempty"`
}

// respondJSON writes a JSON response with the given status code and data.
func respondJSON(w http.ResponseWriter, statusCode int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	if data != nil {
		if err := json.NewEncoder(w).Encode(data); err != nil {
			slog.Error("Failed to encode JSON response", "error", err)
		}
	}
}

// respondError writes a JSON error response.
func respondError(w http.ResponseWriter, statusCode int, message string, details ...string) {
	resp := ErrorResponse{
		Error:   http.StatusText(statusCode),
		Message: message,
	}
	if len(details) > 0 {
		resp.Details = details
	}
	respondJSON(w, statusCode, resp)
}

// handleServiceError maps common service errors to appropriate HTTP status codes.
// Services in this codebase return string-based errors; "not found" suffix is
// the conventional signal for a missing entity.
func handleServiceError(w http.ResponseWriter, err error, entityLabel string) {
	var denied *services.QuestionFullReadDeniedError
	if errors.As(err, &denied) {
		respondError(w, http.StatusForbidden, denied.Error())
		return
	}
	var rejected *services.TransitionRejectedError
	if errors.As(err, &rejected) {
		respondError(w, http.StatusUnprocessableEntity, rejected.ClientMessage)
		return
	}
	if strings.Contains(err.Error(), "not found") {
		respondError(w, http.StatusNotFound, err.Error())
		return
	}
	if entityLabel == "question" {
		if status, ok := questionErrorStatus(err); ok {
			respondError(w, status, err.Error())
			return
		}
	}

	// Generic server error — avoid leaking internal details.
	slog.Error("Service error", "entity", entityLabel, "error", err)
	respondError(w, http.StatusInternalServerError, "internal server error")
}

// questionErrorStatus maps typed caller-correctable Question rule rejections
// to their HTTP status. Unexpected repository and infrastructure errors remain
// unclassified so handleServiceError returns the generic 500 response.
func questionErrorStatus(err error) (int, bool) {
	var ruleErr *services.QuestionRuleError
	if !errors.As(err, &ruleErr) {
		return 0, false
	}
	switch ruleErr.Class {
	case services.QuestionRuleConflict:
		return http.StatusConflict, true
	case services.QuestionRuleValidation:
		return http.StatusBadRequest, true
	default:
		return 0, false
	}
}

// pathParam extracts a named path segment from an HTTP request.
// It uses Go 1.22+ net/http pattern matching ({name} syntax).
func pathParam(r *http.Request, name string) string {
	return r.PathValue(name)
}

// MaxRequestBodyBytes is the maximum allowed JSON request body size (2 MiB)
// for core /api/v1/ handlers, matching the viewer mutation and edit handlers.
const MaxRequestBodyBytes = 2 * 1024 * 1024

// decodeJSONBody enforces MaxRequestBodyBytes via http.MaxBytesReader and
// decodes a JSON request body into dst. It writes 413 on overflow or 400 on
// malformed JSON and returns false when the caller should return early.
func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, MaxRequestBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		respondDecodeError(w, err, "invalid request body")
		return false
	}
	return true
}

// respondDecodeError writes 413 Request Entity Too Large for MaxBytesReader
// overflows and 400 Bad Request for all other decode errors.
func respondDecodeError(w http.ResponseWriter, err error, badRequestMsg string) {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		respondError(w, http.StatusRequestEntityTooLarge, "request body exceeds 2 MiB limit")
		return
	}
	respondError(w, http.StatusBadRequest, badRequestMsg)
}
