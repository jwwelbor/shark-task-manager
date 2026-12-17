// Package gaterun provides lightweight run identifiers, operation digest
// computation, suboperation ID derivation, and status projection types shared
// across internal/runner and internal/gatepersist without importing
// internal/gateresult or internal/services.
package gaterun

import (
	"errors"
	"fmt"
)

// ConflictError reports that a durable run record holds a different digest or
// accepted payload than the incoming replay attempted to persist.
type ConflictError struct {
	Path     string
	Field    string
	Existing string
	Incoming string
}

func (e *ConflictError) Error() string {
	if e.Field != "" {
		return fmt.Sprintf("gaterun: %s conflict (existing %q, incoming %q); conflicting replay rejected", e.Field, e.Existing, e.Incoming)
	}
	return fmt.Sprintf("gaterun: %s already holds a different accepted result; conflicting replay rejected", e.Path)
}

// IsConflict reports whether err is (or wraps) a *ConflictError.
func IsConflict(err error) bool {
	var c *ConflictError
	return errors.As(err, &c)
}
