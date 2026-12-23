package services

import (
	"context"
	"errors"
	"io/fs"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/research"
)

const (
	invalidTransitionMessage = "Transition is not allowed; inspect the entity status and available transitions."
	parkingExitMessage       = "Parking exit is not allowed; use shark status advance to resume or use --force with --reason."
	parkingResumeMessage     = "Parking resume is unresolved; inspect shark status history and correct the history or use --force with --reason."
	researchMessage          = "Research report is missing or invalid; inspect the entity research report and correct its contents."
)

// TransitionRejectedError marks a transition rejection the caller can correct.
type TransitionRejectedError struct {
	ClientMessage string
	Err           error
}

func (e *TransitionRejectedError) Error() string {
	if e == nil || e.Err == nil {
		return "transition rejected"
	}
	return e.Err.Error()
}
func (e *TransitionRejectedError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}
func rejectTransition(err error, message string) error {
	return &TransitionRejectedError{ClientMessage: message, Err: err}
}

// correctableTransitionErrors are rejections whose own text is safe to show and
// tells the caller what to change.
var correctableTransitionErrors = []error{
	ErrReasonRequired,
	ErrForceReasonRequired,
	ErrForceTerminalReopenSourceNotTerminal,
	ErrAdvanceGuardSessionRequired,
	ErrAdvanceGuardFromStatusRequired,
	ErrAdvanceGuardRepeatRejected,
	ErrAdvanceGuardStaleFromStatus,
	ErrAdvanceGuardForceRepeatNotAllowed,
	ErrAdvanceGuardForceRepeatReasonRequired,
}

// ClientRejection returns the message to show when err is a rejection the
// caller can correct. Any other error may hold internal detail and returns
// false.
func ClientRejection(err error) (string, bool) {
	var rejected *TransitionRejectedError
	if errors.As(err, &rejected) {
		return rejected.ClientMessage, true
	}
	var policy *QuestionTransitionPolicyError
	if errors.As(err, &policy) {
		return policy.Error(), true
	}
	for _, known := range correctableTransitionErrors {
		if errors.Is(err, known) {
			return known.Error(), true
		}
	}
	return "", false
}

func markResearchRejection(ctx context.Context, entity models.Entity, cause, rejection error) error {
	if ctx.Err() != nil || entity.GetEntityType() == models.EntityTypeBug {
		return rejection
	}
	var problem *research.ValidationFailure
	if !errors.As(cause, &problem) {
		return rejection
	}
	if problem.Source == research.SourceValidation || (problem.Source == research.SourceRead && errors.Is(cause, fs.ErrNotExist)) {
		return rejectTransition(rejection, researchMessage)
	}
	return rejection
}
