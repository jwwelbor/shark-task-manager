package services

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/research"
)

// TransitionRejectedError marks a transition rejection the caller can correct.
// ClientMessage is the text that is safe to send to a remote caller. The error
// text and the wrapped chain are those of Err.
type TransitionRejectedError struct {
	ClientMessage string
	Err           error
}

func (e *TransitionRejectedError) Error() string { return e.Err.Error() }

// Unwrap exposes the rejection to errors.Is and errors.As.
func (e *TransitionRejectedError) Unwrap() error { return e.Err }

// rejectTransition marks a rejection whose whole text is safe to send.
func rejectTransition(err error) error {
	return &TransitionRejectedError{ClientMessage: err.Error(), Err: err}
}

// markResearchRejection marks a research gate failure the caller can correct:
// a missing or invalid report. The client message names the report relative to
// artifactRoot. Any other failure returns unchanged.
func markResearchRejection(ctx context.Context, root, artifactRoot string, entity models.Entity, cause, rejection error) error {
	if !isResearchReportFault(ctx, root, artifactRoot, entity, cause) {
		return rejection
	}
	return &TransitionRejectedError{ClientMessage: withoutRoot(rejection.Error(), artifactRoot), Err: rejection}
}

// isResearchReportFault rules out a done context, bug reports (read through
// git), read failures, and catalog or entity configuration faults.
func isResearchReportFault(ctx context.Context, root, artifactRoot string, entity models.Entity, cause error) bool {
	if ctx.Err() != nil || entity.GetEntityType() == models.EntityTypeBug {
		return false
	}
	var pathErr *fs.PathError
	if errors.As(cause, &pathErr) && !errors.Is(pathErr, fs.ErrNotExist) {
		return false
	}
	if _, err := research.LoadCatalogContext(ctx, root); err != nil {
		return false
	}
	_, err := research.ArtifactPaths(artifactRoot, entity)
	return err == nil
}

// withoutRoot removes an absolute root from the paths in message.
func withoutRoot(message, root string) string {
	if !filepath.IsAbs(root) {
		return message
	}
	return strings.ReplaceAll(message, filepath.Clean(root)+string(filepath.Separator), "")
}
