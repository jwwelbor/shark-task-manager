package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

type reworkResumePauseVerifier struct {
	notes     *services.NoteService
	evaluator runner.ReworkStopEvaluator
	registry  *services.EntityRegistry
	workflow  *workflow.Service
}

func (v reworkResumePauseVerifier) VerifyPaused(ctx context.Context, entityType models.EntityType, key string) (services.ReworkPauseProof, error) {
	through, err := v.latestNoteID(ctx, entityType, key)
	if err != nil {
		return services.ReworkPauseProof{}, err
	}
	stop, err := v.evaluator.Evaluate(ctx, entityType, key)
	if err != nil {
		return services.ReworkPauseProof{}, fmt.Errorf("derive current rework stop: %w", err)
	}
	if !stop.ShouldPause || stop.Reason == runner.PauseReasonUnknownEvidence {
		return services.ReworkPauseProof{}, errors.New("entity has no determinate automatic rework pause to resume")
	}
	entity, err := v.currentEntity(ctx, entityType, key)
	if err != nil {
		return services.ReworkPauseProof{}, err
	}
	level := v.workflow.ForLevel(string(entityType))
	if !sameNormalizedStatus(level.NormalizeStatus(entity.GetStatus()), level.NormalizeStatus(stop.Status)) {
		return services.ReworkPauseProof{}, errors.New("entity status no longer matches the derived rework pause")
	}
	return services.ReworkPauseProof{ThroughNoteID: through, Status: entity.GetStatus()}, nil
}

func (v reworkResumePauseVerifier) latestNoteID(ctx context.Context, entityType models.EntityType, key string) (int64, error) {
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
	return through, nil
}

func (v reworkResumePauseVerifier) currentEntity(ctx context.Context, entityType models.EntityType, key string) (models.Entity, error) {
	repo, err := v.registry.GetRepository(entityType)
	if err != nil {
		return nil, err
	}
	return repo.GetByKey(ctx, key)
}

func sameNormalizedStatus(observed, derived string) bool {
	return observed != "" && observed == derived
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
	verifier := reworkResumePauseVerifier{notes: notes, registry: GetEntityRegistry(), workflow: GetWorkflowService(), evaluator: runner.ReworkStopEvaluator{
		History: runner.GateResultHistoryReader{Notes: notes}, Workflow: GetWorkflowService(), ProjectRoot: projectRoot,
	}}
	return services.NewReworkResumeService(GetEntityRegistry(), noteRepo, db, repository.NewEntityHistoryRepository(db), repository.NewEntityHistoryRepository(db), verifier)
}
