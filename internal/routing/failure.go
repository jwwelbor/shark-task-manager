package routing

// FailureClass classifies a launcher dispatch failure for fallback and
// step_runs provenance (REQ-F-014).
type FailureClass string

// Failure class tokens (REQ-F-014).
const (
	FailureNone           FailureClass = ""
	FailureMissingCLI     FailureClass = "missing_cli"
	FailureRejectedModel  FailureClass = "rejected_model"
	FailureAuthRequired   FailureClass = "auth_required"
	FailureQuotaExhausted FailureClass = "quota_exhausted"
	FailureInvalidOutput  FailureClass = "invalid_output"
	FailureUnrecognized   FailureClass = "unrecognized"
)

// IsPreWorkEligible reports whether c is one of the four failure classes
// eligible for pre-work fallback when output tokens are known to be zero.
func (c FailureClass) IsPreWorkEligible() bool {
	switch c {
	case FailureMissingCLI, FailureRejectedModel, FailureAuthRequired, FailureQuotaExhausted:
		return true
	default:
		return false
	}
}
