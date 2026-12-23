package commands

import (
	"fmt"
	"os"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/stretchr/testify/require"
)

func assertHandleServiceErrorCode(t *testing.T, err error, entityType, key string, wantCode int) {
	t.Helper()
	var got error
	_ = captureFD(t, &os.Stderr, func() {
		got = handleServiceError(err, entityType, key)
	})
	var exitErr *cli.ExitError
	require.ErrorAs(t, got, &exitErr)
	require.Equal(t, wantCode, exitErr.Code)
	require.True(t, exitErr.Silent)
}

func TestHandleServiceError_Nil(t *testing.T) {
	require.NoError(t, handleServiceError(nil, "task", "E07-F01-001"))
}

func TestHandleServiceError_NotFound_ExitsWithCode1(t *testing.T) {
	assertHandleServiceErrorCode(t, fmt.Errorf("epic not found: E07: %w", repository.ErrNotFound), "epic", "E07", 1)
}

func TestHandleServiceError_DoesNotExist_ExitsWithCode1(t *testing.T) {
	assertHandleServiceErrorCode(t, fmt.Errorf("feature does not exist: E07-F01"), "feature", "E07-F01", 1)
}

func TestHandleServiceError_InvalidTransition_ExitsWithCode3(t *testing.T) {
	assertHandleServiceErrorCode(t, fmt.Errorf("invalid transition from 'todo' to 'completed'"), "task", "E07-F01-001", 3)
}

func TestHandleServiceError_AlreadyExists_ExitsWithCode3(t *testing.T) {
	assertHandleServiceErrorCode(t, fmt.Errorf("epic already exists: E07"), "epic", "E07", 3)
}

func TestHandleServiceError_ValidationFailed_ExitsWithCode3(t *testing.T) {
	assertHandleServiceErrorCode(t, fmt.Errorf("validation failed: title cannot be empty"), "task", "E07-F01-001", 3)
}

func TestHandleServiceError_CannotBeEmpty_ExitsWithCode3(t *testing.T) {
	assertHandleServiceErrorCode(t, fmt.Errorf("title cannot be empty"), "task", "E07-F01-001", 3)
}

func TestHandleServiceError_CannotStart_ExitsWithCode3(t *testing.T) {
	assertHandleServiceErrorCode(t, fmt.Errorf("cannot start task in status completed"), "task", "E07-F01-001", 3)
}

func TestHandleServiceError_CannotComplete_ExitsWithCode3(t *testing.T) {
	assertHandleServiceErrorCode(t, fmt.Errorf("cannot complete task in status todo"), "task", "E07-F01-001", 3)
}

func TestHandleServiceError_GenericError_ExitsWithCode2(t *testing.T) {
	assertHandleServiceErrorCode(t, fmt.Errorf("database connection failed"), "task", "E07-F01-001", 2)
}

func TestHandleServiceError_SystemError_ExitsWithCode2(t *testing.T) {
	assertHandleServiceErrorCode(t, fmt.Errorf("unexpected internal error"), "feature", "E07-F01", 2)
}
