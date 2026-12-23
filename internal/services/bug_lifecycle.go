package services

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/fileops"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/utils"
)

// CreateBug creates a new bug with auto-generated key and slug.
//
// If input.Severity is empty, it defaults to BugSeverityMedium (B008).
// Returns the created bug, a boolean indicating whether an existing markdown
// file was linked (vs. a fresh placeholder being written), and any error.
func (s *BugService) CreateBug(ctx context.Context, input CreateBugInput) (*models.Bug, bool, error) {
	if err := s.validateAndNormalizeCreateBug(ctx, &input); err != nil {
		return nil, false, err
	}
	key, err := s.repo.GetNextKey(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("failed to generate bug key: %w", err)
	}
	bug, filePath := s.buildNewBug(key, input)
	if err := s.repo.Create(ctx, bug); err != nil {
		return nil, false, fmt.Errorf("failed to create bug: %w", err)
	}
	if input.Force {
		if err := s.attachTagsAndIndex(ctx, bug.ID, input.Tags); err != nil {
			return nil, false, err
		}
	}
	fileWasLinked, err := s.writeBugMarkdown(ctx, bug, filePath, input)
	if err != nil {
		return nil, false, err
	}
	if !input.Force {
		if err := s.attachTagsAndIndex(ctx, bug.ID, input.Tags); err != nil {
			return nil, false, err
		}
	}
	return bug, fileWasLinked, nil
}

func (s *BugService) validateAndNormalizeCreateBug(ctx context.Context, input *CreateBugInput) error {
	if strings.TrimSpace(input.Title) == "" {
		return fmt.Errorf("bug title cannot be empty")
	}
	if strings.TrimSpace(string(input.Severity)) == "" {
		input.Severity = models.BugSeverityMedium
	}
	if !models.ValidBugSeverities[input.Severity] {
		return fmt.Errorf("invalid severity %q: must be one of critical, high, medium, low", input.Severity)
	}
	if err := s.validateCreateBugLink(ctx, input.LinkedEntityType, input.LinkedEntityKey); err != nil {
		return err
	}
	if err := enforceSizeRequired(s.sizeCfg, models.EntityTypeBug, input.Size); err != nil {
		return err
	}
	return enforceTagsRequired(ctx, s.tagSvc, models.EntityTypeBug, input.Tags)
}

func (s *BugService) validateCreateBugLink(ctx context.Context, entityType, entityKey string) error {
	if entityType == "" && entityKey == "" {
		return nil
	}
	if entityType == "" || entityKey == "" {
		return fmt.Errorf("both linked_entity_type and linked_entity_key must be provided together")
	}
	if err := s.validateLinkedEntity(ctx, entityType, entityKey); err != nil {
		return fmt.Errorf("linked entity validation failed: %w", err)
	}
	return nil
}

func (s *BugService) buildNewBug(key string, input CreateBugInput) (*models.Bug, string) {
	defaultStatus := s.workflowSvc.GetDefaultStatus()
	slug := utils.GenerateSlug(input.Title)
	bug := &models.Bug{
		BaseEntity: models.BaseEntity{
			Key:   key,
			Title: input.Title,
			Slug:  &slug,
			Size:  input.Size,
		},
		Status:   models.BugStatus(defaultStatus),
		Severity: input.Severity,
	}
	if input.Description != "" {
		bug.Description = &input.Description
	}
	if input.LinkedEntityType != "" {
		bug.LinkedEntityType = &input.LinkedEntityType
		bug.LinkedEntityKey = &input.LinkedEntityKey
	}
	filePath := filepath.Join("docs", "plan", "bugs", key+".md")
	if input.FilePath != nil && *input.FilePath != "" {
		filePath = *input.FilePath
	}
	bug.FilePath = &filePath
	return bug, filePath
}

func (s *BugService) writeBugMarkdown(ctx context.Context, bug *models.Bug, filePath string, input CreateBugInput) (bool, error) {
	content := s.generateMarkdown(bug)
	if input.Body != "" {
		content = fileops.ReplaceBodyAfterFrontmatter(content, input.Body)
	}
	writer := fileops.NewEntityFileWriter()
	writeResult, writeErr := writer.WriteEntityFile(fileops.WriteOptions{
		Content:        []byte(content),
		ProjectRoot:    s.projectRoot,
		FilePath:       filePath,
		EntityType:     "bug",
		UseAtomicWrite: !input.Force,
		Force:          input.Force,
	})
	if writeErr != nil && input.Force {
		slog.Warn("failed to write bug file", "path", filePath, "error", writeErr)
	} else if writeErr != nil {
		return false, rollbackPublication(ctx, s.repo.Delete, bug.ID, "bug", "bug row", writeErr)
	}
	return writeResult != nil && writeResult.Linked, nil
}

// generateMarkdown produces a markdown document for a newly created bug.
func (s *BugService) generateMarkdown(bug *models.Bug) string {
	var sb strings.Builder

	sb.WriteString("---\n")
	sb.WriteString(fmt.Sprintf("bug_key: %s\n", bug.Key))
	sb.WriteString(fmt.Sprintf("title: %s\n", bug.Title))
	sb.WriteString(fmt.Sprintf("severity: %s\n", bug.Severity))
	if bug.Slug != nil {
		sb.WriteString(fmt.Sprintf("slug: %s\n", *bug.Slug))
	}
	sb.WriteString("---\n\n")
	sb.WriteString(fmt.Sprintf("# %s\n\n", bug.Title))
	sb.WriteString("## Description\n\n")

	if bug.Description != nil {
		sb.WriteString(*bug.Description + "\n\n")
	} else {
		sb.WriteString("[Describe the bug and how to reproduce it]\n\n")
	}

	sb.WriteString("## Expected Behavior\n\n")
	sb.WriteString("[What should happen?]\n\n")
	sb.WriteString("## Actual Behavior\n\n")
	sb.WriteString("[What actually happens?]\n\n")
	sb.WriteString("## Steps to Reproduce\n\n")
	sb.WriteString("1. \n\n")
	sb.WriteString("## Fix Notes\n\n")
	sb.WriteString("[Notes on the fix once resolved]\n")

	return sb.String()
}

// UpdateBug applies partial updates to a bug.
func (s *BugService) UpdateBug(ctx context.Context, key string, updates BugUpdates) (*models.Bug, error) {
	bug, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get bug %s: %w", key, err)
	}
	expectedStatus := bug.Status

	if err := s.applyBugUpdates(ctx, bug, updates); err != nil {
		return nil, err
	}
	updated, err := s.repo.UpdateIfStatus(ctx, bug, expectedStatus)
	if err != nil {
		return nil, fmt.Errorf("failed to update bug %s: %w", key, err)
	}
	if !updated {
		return nil, fmt.Errorf("failed to update bug %s: %w", key, ErrAdvanceGuardStaleFromStatus)
	}
	if err := s.attachTagsAndIndex(ctx, bug.ID, updates.Tags); err != nil {
		return nil, err
	}
	return bug, nil
}

func (s *BugService) applyBugUpdates(ctx context.Context, bug *models.Bug, updates BugUpdates) error {
	if err := applyBugScalarUpdates(bug, updates); err != nil {
		return err
	}
	if updates.LinkedEntityType != nil || updates.LinkedEntityKey != nil {
		return s.applyBugLinkUpdate(ctx, bug, updates.LinkedEntityType, updates.LinkedEntityKey)
	}
	return nil
}

func applyBugScalarUpdates(bug *models.Bug, updates BugUpdates) error {
	if updates.Title != nil {
		if strings.TrimSpace(*updates.Title) == "" {
			return fmt.Errorf("bug title cannot be empty")
		}
		bug.Title = *updates.Title
		slug := utils.GenerateSlug(bug.Title)
		bug.Slug = &slug
	}
	if updates.Description != nil {
		bug.Description = updates.Description
	}
	if updates.Severity != nil {
		if !models.ValidBugSeverities[*updates.Severity] {
			return fmt.Errorf("invalid severity %q: must be one of critical, high, medium, low", *updates.Severity)
		}
		bug.Severity = *updates.Severity
	}
	if updates.FilePath != nil {
		bug.FilePath = updates.FilePath
	}
	if updates.ClearSize {
		bug.Size = nil
	} else if updates.Size != nil {
		bug.Size = updates.Size
	}
	return nil
}

func (s *BugService) applyBugLinkUpdate(ctx context.Context, bug *models.Bug, typePtr, keyPtr *string) error {
	entityType, entityKey := "", ""
	if typePtr != nil {
		entityType = *typePtr
	}
	if keyPtr != nil {
		entityKey = *keyPtr
	}
	if entityType == "" && entityKey == "" {
		bug.LinkedEntityType = nil
		bug.LinkedEntityKey = nil
		return nil
	}
	if entityType == "" || entityKey == "" {
		return fmt.Errorf("both linked_entity_type and linked_entity_key must be provided together")
	}
	if err := s.validateLinkedEntity(ctx, entityType, entityKey); err != nil {
		return fmt.Errorf("linked entity validation failed: %w", err)
	}
	bug.LinkedEntityType = &entityType
	bug.LinkedEntityKey = &entityKey
	return nil
}

// DeleteBug deletes a bug by its key.
func (s *BugService) DeleteBug(ctx context.Context, key string) error {
	bug, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return fmt.Errorf("failed to get bug %s: %w", key, err)
	}

	if err := s.repo.Delete(ctx, bug.ID); err != nil {
		return fmt.Errorf("failed to delete bug %s: %w", key, err)
	}
	return removeEntityFromIndexIfConfigured(ctx, s.searchIndexer, models.EntityTypeBug, bug.ID)
}

// TransitionStatus transitions a bug to a specific status with workflow validation.
// Delegates to EntityService.TransitionStatus for shared transition logic.
func (s *BugService) TransitionStatus(ctx context.Context, key string, targetStatus string, opts TransitionOptions) (*TransitionResult, error) {
	result, err := s.entitySvc.TransitionStatus(
		ctx, s.entityRepo, models.EntityTypeBug, key, targetStatus, opts,
		SimpleTransitionFeatures(),
		s.makeResolveActionFn(),
	)
	if err != nil {
		return nil, err
	}
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeBug, result.EntityID); err != nil {
		return nil, err
	}
	return result, nil
}

// GetNextStatus returns the available transitions for the current status of a bug.
func (s *BugService) GetNextStatus(ctx context.Context, key string) (*NextStatusInfo, error) {
	return s.entitySvc.GetNextStatus(
		ctx, s.entityRepo, models.EntityTypeBug, key,
		s.makeResolveActionFn(),
	)
}

// GetNextStatusForBug returns available transitions for a pre-fetched bug, avoiding a DB re-fetch.
func (s *BugService) GetNextStatusForBug(bug *models.Bug) *NextStatusInfo {
	return s.entitySvc.GetNextStatusForEntity(
		models.EntityTypeBug, bug.Key, bug,
		s.makeResolveActionFn(),
	)
}

// TriageBug triages a bug by setting its severity and advancing it from its
// initial or parking status to the workflow's triage target when reachable.
func (s *BugService) TriageBug(ctx context.Context, key string, input TriageBugInput) (*models.Bug, error) {
	if !models.ValidBugSeverities[models.BugSeverity(input.Severity)] {
		return nil, fmt.Errorf("invalid severity %q: must be one of critical, high, medium, low", input.Severity)
	}
	bug, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get bug %s: %w", key, err)
	}
	expectedStatus := bug.Status
	bug.Severity = models.BugSeverity(input.Severity)

	if err := s.maybeAdvanceBugForTriage(ctx, key, bug, expectedStatus); err != nil {
		return nil, err
	}
	updated, err := s.repo.UpdateIfStatus(ctx, bug, expectedStatus)
	if err != nil {
		return nil, fmt.Errorf("failed to triage bug %s: %w", key, err)
	}
	if !updated {
		return nil, fmt.Errorf("failed to triage bug %s: %w", key, ErrAdvanceGuardStaleFromStatus)
	}
	if !strings.EqualFold(string(expectedStatus), string(bug.Status)) {
		recordEntityHistory(ctx, s.entitySvc.historyRepo, models.EntityTypeBug, bug.ID, string(expectedStatus), string(bug.Status), false, EntityHistoryOpts{})
	}
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeBug, bug.ID); err != nil {
		return nil, err
	}
	return bug, nil
}

func (s *BugService) shouldAttemptBugTriageAdvance(status models.BugStatus) bool {
	initial := s.workflowSvc.GetInitialStatusString()
	norm := s.workflowSvc.NormalizeStatus(string(status))
	return strings.EqualFold(norm, s.workflowSvc.NormalizeStatus(initial)) || s.workflowSvc.IsParkingStatus(string(status))
}

func (s *BugService) resolveBugTriageTarget() (string, error) {
	initial := s.workflowSvc.GetInitialStatusString()
	if target := s.findTriageTransitionTarget(initial, "triage"); target != "" {
		return target, nil
	}
	if target := s.findTriageTransitionTarget(initial, "development"); target != "" {
		return target, nil
	}
	target, err := s.workflowSvc.StatusForPhase("triage")
	if err == nil && strings.TrimSpace(target) != "" {
		return s.workflowSvc.NormalizeStatus(target), nil
	}
	if err != nil && !isNoCandidateError(err) {
		return "", err
	}
	return "triaged", nil
}

func (s *BugService) findTriageTransitionTarget(initial, wantPhase string) string {
	initialNorm := s.workflowSvc.NormalizeStatus(initial)
	for _, candidate := range s.workflowSvc.GetValidTransitions(initial) {
		norm := s.workflowSvc.NormalizeStatus(candidate)
		if strings.EqualFold(norm, initialNorm) || s.workflowSvc.IsParkingStatus(norm) || s.workflowSvc.IsTerminalStatus(norm) {
			continue
		}
		if strings.EqualFold(s.workflowSvc.GetStatusMetadata(norm).Phase, wantPhase) {
			return norm
		}
	}
	return ""
}

func (s *BugService) maybeAdvanceBugForTriage(ctx context.Context, key string, bug *models.Bug, expectedStatus models.BugStatus) error {
	if !s.shouldAttemptBugTriageAdvance(bug.Status) {
		return nil
	}
	target, err := s.resolveBugTriageTarget()
	if err != nil {
		return err
	}
	target = s.workflowSvc.NormalizeStatus(target)
	for _, t := range s.workflowSvc.GetValidTransitions(string(bug.Status)) {
		if !strings.EqualFold(s.workflowSvc.NormalizeStatus(t), target) {
			continue
		}
		from := s.workflowSvc.NormalizeStatus(string(expectedStatus))
		if err := s.entitySvc.validateTransitionEvidence(ctx, models.EntityTypeBug, key, bug, from, t, TransitionOptions{}); err != nil {
			return err
		}
		bug.Status = models.BugStatus(t)
		return nil
	}
	return nil
}

// makeResolveActionFn returns a ResolveActionFn callback that generates
// Bug-specific placeholders for orchestrator action resolution.
func (s *BugService) makeResolveActionFn() ResolveActionFn {
	return func(entity models.Entity, status string) *config.PopulatedAction {
		bug, ok := entity.(*models.Bug)
		if !ok {
			return nil
		}
		placeholders := config.BugPlaceholders(bug)
		// Fresh transition context: suppress RESUME CONTEXT preamble in templates.
		// is_resume="true" is reserved for shark get (GetOrchestratorAction).
		placeholders["is_resume"] = "false"
		return s.entitySvc.ResolveActionForStatus(status, placeholders)
	}
}

// GetOrchestratorAction returns the orchestrator action for the bug's current status.
// Used by shark get — entity is already in this status, so RESUME CONTEXT preamble is shown.
func (s *BugService) GetOrchestratorAction(bug *models.Bug) *config.PopulatedAction {
	placeholders := config.BugPlaceholders(bug)
	placeholders["is_resume"] = "true"
	return s.entitySvc.ResolveActionForStatus(string(bug.Status), placeholders)
}
