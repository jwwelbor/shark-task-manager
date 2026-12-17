package gaterun

import (
	"fmt"
	"regexp"
)

// runIDPattern anchors the accepted run_id shape: it must start with an
// alphanumeric character and contain only alphanumerics, "-", "_", and "."
// thereafter.
var runIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ValidateRunID rejects empty, oversized, path-escaping, or otherwise
// disallowed run_id values.
func ValidateRunID(runID string) error {
	if runID == "" {
		return fmt.Errorf("gaterun: run_id must not be empty")
	}
	if !runIDPattern.MatchString(runID) {
		return fmt.Errorf("gaterun: run_id %q contains disallowed characters or exceeds 128 bytes", runID)
	}
	return nil
}
