// Package transitionerror projects task transition errors shared by HTTP APIs.
package transitionerror

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// WriteDependencyHold returns true only for a task dependency hold selection
// failure, preserving unrelated workflow errors for their existing handlers.
func WriteDependencyHold(w http.ResponseWriter, err error) bool {
	var hold *models.DependencyHoldSelectionError
	if !errors.As(err, &hold) {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusConflict)
	_ = json.NewEncoder(w).Encode(struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}{http.StatusText(http.StatusConflict), hold.Error()})
	return true
}
