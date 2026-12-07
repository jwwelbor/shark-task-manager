package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

type reworkResumePauseVerifier struct {
	notes     *services.NoteService
	evaluator runner.ReworkStopEvaluator
}

func (v reworkResumePauseVerifier) VerifyPaused(ctx context.Context, entityType models.EntityType, key string) (int64, error) {
	notes, err := v.notes.ListNotes(ctx, entityType, key, nil)
	if err != nil {
		return 0, fmt.Errorf("read pause evidence: %w", err)
	}
	var through int64
	for _, row := range notes {
		if row != nil && row.ID > through {
			through = row.ID
		}
	}
	stop, err := v.evaluator.Evaluate(ctx, entityType, key)
	if err != nil {
		return 0, fmt.Errorf("derive current rework stop: %w", err)
	}
	if !stop.ShouldPause || stop.Reason == runner.PauseReasonUnknownEvidence {
		return 0, errors.New("entity has no determinate automatic rework pause to resume")
	}
	return through, nil
}

// GetReworkResumeService returns a ReworkResumeService over the global
// database. Creates a new instance each call (lightweight, no shared state).
func GetReworkResumeService(ctx context.Context) (*services.ReworkResumeService, error) {
	db, err := GetDB(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get database for ReworkResumeService: %w", err)
	}
	notes, err := GetNoteService(ctx)
	if err != nil {
		return nil, err
	}
	projectRoot, err := FindProjectRoot()
	if err != nil {
		return nil, fmt.Errorf("locate project for rework pause evidence: %w", err)
	}
	noteRepo := repository.NewEntityNoteRepository(db)
	verifier := reworkResumePauseVerifier{notes: notes, evaluator: runner.ReworkStopEvaluator{
		History: runner.GateResultHistoryReader{Notes: notes}, Workflow: GetWorkflowService(), ProjectRoot: projectRoot,
	}}
	return services.NewReworkResumeService(GetEntityRegistry(), noteRepo, db, repository.NewEntityHistoryRepository(db), verifier)
}
