package commands

import (
	"context"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

func withBugReviewCoverage(next func(context.Context, gatepersist.Request) error, notes gatepersist.NoteReader, history gatepersist.HistoryReader, wf *workflow.Service) func(context.Context, gatepersist.Request) error {
	return func(ctx context.Context, req gatepersist.Request) error {
		if err := runner.PrepareBugReviewCoverage(ctx, req, notes, history, wf); err != nil {
			return err
		}
		return next(ctx, req)
	}
}
