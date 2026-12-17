package gaterun

import "testing"

func TestValidateRunID(t *testing.T) {
	valid := []string{"a", "run-1", "Run_ID.2", "0123456789"}
	for _, id := range valid {
		if err := ValidateRunID(id); err != nil {
			t.Errorf("ValidateRunID(%q) = %v, want nil", id, err)
		}
	}

	invalid := []string{
		"",
		".",
		"..",
		"/etc/passwd",
		"../escape",
		"a/b",
		"a\\b",
		"-leading-dash",
		".leading-dot",
	}
	for _, id := range invalid {
		if err := ValidateRunID(id); err == nil {
			t.Errorf("ValidateRunID(%q) = nil, want error", id)
		}
	}
}
