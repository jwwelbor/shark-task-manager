package gateresult

import "testing"

func TestIsBlockingSeverity(t *testing.T) {
	tests := []struct {
		severity string
		want     bool
	}{
		{severity: "", want: false},
		{severity: "   ", want: false},
		{severity: "blocker", want: true},
		{severity: "Blocker", want: true},
		{severity: "blocking", want: true},
		{severity: "critical", want: true},
		{severity: "CRITICAL", want: true},
		{severity: "high", want: true},
		{severity: "HIGH", want: true},
		{severity: " major ", want: true},
		{severity: "unknown-sev", want: true},
		{severity: "p0", want: true},
		{severity: "non-blocker", want: false},
		{severity: "non_blocker", want: false},
		{severity: "nonblocker", want: false},
		{severity: "NON-BLOCKER", want: false},
		{severity: "medium", want: false},
		{severity: "moderate", want: false},
		{severity: "minor", want: false},
		{severity: "low", want: false},
		{severity: "nit", want: false},
		{severity: "info", want: false},
		{severity: "informational", want: false},
		{severity: "warning", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.severity, func(t *testing.T) {
			if got := IsBlockingSeverity(tc.severity); got != tc.want {
				t.Fatalf("IsBlockingSeverity(%q) = %v, want %v", tc.severity, got, tc.want)
			}
		})
	}
}
