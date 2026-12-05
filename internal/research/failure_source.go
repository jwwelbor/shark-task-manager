package research

// FailureSource identifies the operation that produced a validation error.
type FailureSource string

const (
	SourceCatalog    FailureSource = "catalog"
	SourcePath       FailureSource = "path"
	SourceRead       FailureSource = "read"
	SourceValidation FailureSource = "validation"
)

// ValidationFailure preserves the original error and its source operation.
type ValidationFailure struct {
	Source FailureSource
	Err    error
}

func (e *ValidationFailure) Error() string { return e.Err.Error() }
func (e *ValidationFailure) Unwrap() error { return e.Err }
func failure(source FailureSource, err error) error {
	if err == nil {
		return nil
	}
	return &ValidationFailure{Source: source, Err: err}
}
