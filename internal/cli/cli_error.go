package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// CLIError represents a structured error response for JSON output mode.
// When --json is active, all errors are output as structured JSON on stdout
// instead of human-readable messages on stderr.
type CLIError struct {
	Error            bool                    `json:"error"`
	Code             string                  `json:"code"`
	Message          string                  `json:"message"`
	Entity           string                  `json:"entity,omitempty"`
	EntityKey        string                  `json:"entity_key,omitempty"`
	CurrentStatus    string                  `json:"current_status,omitempty"`
	ValidTransitions []string                `json:"valid_transitions,omitempty"`
	QuestionBlock    *services.QuestionBlock `json:"question_block,omitempty"`
}

// Error code constants for structured error responses
const (
	ErrCodeNotFound          = "NOT_FOUND"
	ErrCodeInvalidTransition = "INVALID_TRANSITION"
	ErrCodeValidationError   = "VALIDATION_ERROR"
	ErrCodeDatabaseError     = "DATABASE_ERROR"
	ErrCodeInvalidArgs       = "INVALID_ARGS"
	ErrCodeCommandError      = "COMMAND_ERROR"
	ErrCodeQuestionBlocked   = "QUESTION_BLOCKED"
)

// ExitError carries an explicit process exit code through the Cobra RunE chain
// so handlers return errors instead of calling os.Exit directly, allowing
// cli.Execute() to run metrics, observability shutdown, and CloseDB().
// When Silent is true, handleExecuteError suppresses duplicate stderr/stdout
// output because the handler already printed via cli.Error or cli.ErrorJSON.
type ExitError struct {
	Code   int
	Err    error
	Silent bool
}

// Error returns the wrapped error message, or a fallback exit-code string.
func (e *ExitError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("exit code %d", e.Code)
}

// Unwrap returns the underlying error so errors.Is and errors.As traverse it.
func (e *ExitError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// NewExitError constructs an ExitError whose message should be printed by handleExecuteError.
func NewExitError(code int, err error) *ExitError {
	return &ExitError{Code: code, Err: err}
}

// NewSilentExitError constructs an ExitError when the caller has already emitted
// user-facing error output via cli.Error or cli.ErrorJSON.
func NewSilentExitError(code int, err error) *ExitError {
	return &ExitError{Code: code, Err: err, Silent: true}
}

// ErrorJSON outputs a structured CLIError. In JSON mode, it outputs the full
// CLIError struct as JSON to stdout. In human mode, it falls back to the
// standard Error() function with e.Message.
func ErrorJSON(e CLIError) {
	e.Error = true
	if GlobalConfig.JSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(e); err != nil {
			// Fallback: write raw message to stderr if JSON encoding fails
			fmt.Fprintln(os.Stderr, "Error:", e.Message)
		}
	} else {
		Error(e.Message)
	}
}
