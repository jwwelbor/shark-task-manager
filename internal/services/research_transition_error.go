package services

// ResearchTransitionError identifies a failure while validating research for a transition.
// Its cause remains available to internal callers without exposing it in public run results.
type ResearchTransitionError struct{ Err error }

func wrapResearchTransition(err error) error {
	if err == nil {
		return nil
	}
	return &ResearchTransitionError{Err: err}
}

func (e *ResearchTransitionError) Error() string {
	if e == nil || e.Err == nil {
		return "research transition failed"
	}
	return e.Err.Error()
}

func (e *ResearchTransitionError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}
