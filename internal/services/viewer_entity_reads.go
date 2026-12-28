// Package services provides the business logic layer for the shark task manager.
package services

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// History returns the status-change history for the entity identified by key.
// The entity type is detected from the key format.
// Returns a NotFoundError-wrapped error if the key cannot be resolved to an entity.
func (s *ViewerService) History(ctx context.Context, key string) (*HistoryResponse, error) {
	entityType, err := detectEntityType(key)
	if err != nil {
		return nil, fmt.Errorf("viewer history: %w", err)
	}

	entityID, err := s.resolveEntityID(ctx, entityType, key)
	if err != nil {
		return nil, fmt.Errorf("viewer history: %w", err)
	}

	records, err := s.historyRepo.ListByEntity(ctx, entityType, entityID)
	if err != nil {
		return nil, fmt.Errorf("viewer history: failed to list history for %s %s: %w", entityType, key, err)
	}

	return &HistoryResponse{
		EntityType: entityType,
		EntityKey:  key,
		Records:    records,
	}, nil
}

// Notes returns the notes for the entity identified by key.
// The entity type is detected from the key format.
// Returns a NotesResponse with an empty (non-nil) Notes slice when noteRepo is nil
// or the entity has no notes — satisfying AC-020.1 and AC-T2.
func (s *ViewerService) Notes(ctx context.Context, key string) (*NotesResponse, error) {
	entityType, err := detectEntityType(key)
	if err != nil {
		return nil, fmt.Errorf("viewer notes: %w", err)
	}

	normalizedKey := strings.ToUpper(strings.TrimSpace(key))
	out := &NotesResponse{
		EntityType: entityType,
		EntityKey:  normalizedKey,
		Notes:      []NoteDTO{},
	}

	if s.noteRepo == nil {
		return out, nil
	}

	entityID, err := s.resolveEntityID(ctx, entityType, key)
	if err != nil {
		return nil, fmt.Errorf("viewer notes: %w", err)
	}

	raw, err := s.noteRepo.GetByEntity(ctx, entityType, entityID)
	if err != nil {
		return nil, fmt.Errorf("viewer notes: failed to load notes for %s %s: %w", entityType, key, err)
	}

	// Repo returns ASC; reverse for DESC order (AC-020.2 / AC-T1).
	out.Notes = make([]NoteDTO, 0, len(raw))
	for i := len(raw) - 1; i >= 0; i-- {
		n := raw[i]
		createdBy := ""
		if n.CreatedBy != nil {
			createdBy = *n.CreatedBy
		}
		out.Notes = append(out.Notes, NoteDTO{
			ID:        n.ID,
			NoteType:  string(n.NoteType),
			Content:   n.Content,
			CreatedBy: createdBy,
			CreatedAt: n.CreatedAt.UTC().Format(time.RFC3339),
		})
	}

	return out, nil
}

// RelatedDocs returns the related documents for the entity identified by key.
// The entity type is detected from the key format.
// Returns a RelatedDocsResponse with an empty (non-nil) Docs slice when
// docByEntityRepo is nil or the entity has no docs — satisfying AC-021.1 and AC-T3.
func (s *ViewerService) RelatedDocs(ctx context.Context, key string) (*RelatedDocsResponse, error) {
	entityType, err := detectEntityType(key)
	if err != nil {
		return nil, fmt.Errorf("viewer related-docs: %w", err)
	}

	normalizedKey := strings.ToUpper(strings.TrimSpace(key))
	out := &RelatedDocsResponse{
		EntityType: entityType,
		EntityKey:  normalizedKey,
		Docs:       []RelatedDocDTO{},
	}

	if s.docByEntityRepo == nil {
		return out, nil
	}

	entityID, err := s.resolveEntityID(ctx, entityType, key)
	if err != nil {
		return nil, fmt.Errorf("viewer related-docs: %w", err)
	}

	raw, err := s.docByEntityRepo.ListForEntity(ctx, entityType, entityID)
	if err != nil {
		return nil, fmt.Errorf("viewer related-docs: failed to load docs for %s %s: %w", entityType, key, err)
	}

	out.Docs = make([]RelatedDocDTO, 0, len(raw))
	for _, d := range raw {
		out.Docs = append(out.Docs, RelatedDocDTO{
			ID:       d.ID,
			Title:    d.Title,
			FilePath: d.FilePath,
		})
	}

	return out, nil
}

// detectEntityType infers the entity type from the key format using the keys package
// validation helpers. The check order ensures short task keys (E##-F##-###) are
// tested before feature keys (E##-F##), which is a strict prefix.
func detectEntityType(key string) (models.EntityType, error) {
	upper := strings.ToUpper(strings.TrimSpace(key))
	switch {
	case keys.IsShortTaskKey(upper) || keys.IsTaskKey(upper):
		return models.EntityTypeTask, nil
	case keys.IsFeatureKey(upper):
		return models.EntityTypeFeature, nil
	case keys.IsEpicKey(upper):
		return models.EntityTypeEpic, nil
	case keys.IsBugKey(upper):
		return models.EntityTypeBug, nil
	case keys.IsChangeCardKey(upper):
		return models.EntityTypeChange, nil
	case keys.IsTechDebtKey(upper):
		return models.EntityTypeTechDebt, nil
	case keys.IsQuestionKey(upper):
		return models.EntityTypeQuestion, nil
	case keys.IsIdeaKey(upper):
		return models.EntityTypeIdea, nil
	}
	return "", fmt.Errorf("unrecognized entity key format: %q", key)
}

// resolveEntityID looks up the entity by key and returns its database ID.
func (s *ViewerService) resolveEntityID(ctx context.Context, entityType models.EntityType, key string) (int64, error) {
	switch entityType {
	case models.EntityTypeEpic:
		return s.resolveEpicID(ctx, key)
	case models.EntityTypeFeature:
		return s.resolveFeatureID(ctx, key)
	case models.EntityTypeTask:
		return s.resolveTaskID(ctx, key)
	case models.EntityTypeBug:
		return s.resolveBugID(ctx, key)
	case models.EntityTypeChange:
		return s.resolveChangeCardID(ctx, key)
	case models.EntityTypeTechDebt:
		return s.resolveTechDebtID(ctx, key)
	case models.EntityTypeQuestion:
		return s.resolveQuestionID(ctx, key)
	case models.EntityTypeIdea:
		return s.resolveIdeaID(ctx, key)
	default:
		return 0, fmt.Errorf("unsupported entity type for history lookup: %q", entityType)
	}
}

func (s *ViewerService) resolveEpicID(ctx context.Context, key string) (int64, error) {
	epic, err := s.findEpicByKey(ctx, key)
	if err != nil {
		return 0, err
	}
	return epic.ID, nil
}

func (s *ViewerService) findEpicByKey(ctx context.Context, key string) (*models.Epic, error) {
	epics, err := s.epicRepo.List(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to look up epic %q: %w", key, err)
	}
	upper := strings.ToUpper(key)
	for _, e := range epics {
		if strings.ToUpper(e.Key) == upper {
			return e, nil
		}
	}
	return nil, fmt.Errorf("epic not found: %q", key)
}

func (s *ViewerService) resolveFeatureID(ctx context.Context, key string) (int64, error) {
	f, err := s.featureRepo.GetByKey(ctx, key)
	if err != nil {
		return 0, fmt.Errorf("failed to look up feature %q: %w", key, err)
	}
	return f.ID, nil
}

func (s *ViewerService) resolveTaskID(ctx context.Context, key string) (int64, error) {
	t, err := s.taskRepo.GetByKey(ctx, key)
	if err != nil {
		return 0, fmt.Errorf("failed to look up task %q: %w", key, err)
	}
	return t.ID, nil
}

func (s *ViewerService) resolveBugID(ctx context.Context, key string) (int64, error) {
	if s.bugListRepo == nil {
		return 0, fmt.Errorf("bug history lookup not available")
	}
	b, err := s.bugListRepo.GetByKey(ctx, key)
	if err != nil {
		return 0, fmt.Errorf("failed to look up bug %q: %w", key, err)
	}
	return b.ID, nil
}

func (s *ViewerService) resolveChangeCardID(ctx context.Context, key string) (int64, error) {
	if s.changeCardListRepo == nil {
		return 0, fmt.Errorf("change card history lookup not available")
	}
	cc, err := s.changeCardListRepo.GetByKey(ctx, key)
	if err != nil {
		return 0, fmt.Errorf("failed to look up change card %q: %w", key, err)
	}
	return cc.ID, nil
}

func (s *ViewerService) resolveTechDebtID(ctx context.Context, key string) (int64, error) {
	if s.techDebtRepo == nil {
		return 0, fmt.Errorf("tech debt history lookup not available")
	}
	td, err := s.techDebtRepo.GetByKey(ctx, key)
	if err != nil {
		return 0, fmt.Errorf("failed to look up tech debt %q: %w", key, err)
	}
	if td == nil {
		return 0, fmt.Errorf("tech debt %q not found", key)
	}
	return td.ID, nil
}

func (s *ViewerService) resolveQuestionID(ctx context.Context, key string) (int64, error) {
	if s.questionRepo == nil {
		return 0, fmt.Errorf("question history lookup not available")
	}
	q, err := s.questionRepo.GetByKey(ctx, key)
	if err != nil {
		return 0, fmt.Errorf("failed to look up question %q: %w", key, err)
	}
	if q == nil {
		return 0, fmt.Errorf("question not found: %q", key)
	}
	return q.ID, nil
}

func (s *ViewerService) resolveIdeaID(ctx context.Context, key string) (int64, error) {
	if s.ideaRepo == nil {
		return 0, fmt.Errorf("idea history lookup not available")
	}
	idea, err := s.ideaRepo.GetByKey(ctx, key)
	if err != nil {
		return 0, fmt.Errorf("failed to look up idea %q: %w", key, err)
	}
	if idea == nil {
		return 0, fmt.Errorf("idea not found: %q", key)
	}
	return idea.ID, nil
}

// File reads an entity's markdown file, guarding against path traversal with
// filepath.EvalSymlinks and enforcing a 2 MiB size limit.
//
// Returns:
//   - FileResponse{Exists:false} (no error) when the file is absent or the entity has no file_path.
//   - SecurityError when the resolved path lies outside the project root.
//   - FileTooLargeError when the file exceeds 2 MiB.
//   - FileResponse{Exists:true, Content:..., Path:relPath} on success.
func (s *ViewerService) File(ctx context.Context, key string) (*FileResponse, error) {
	// Ideas have no file_path; synthesize markdown from stored fields.
	if keys.IsIdeaKey(strings.ToUpper(strings.TrimSpace(key))) {
		return s.synthesizeIdeaContent(ctx, key)
	}

	entityType, err := detectEntityType(key)
	if err != nil {
		return nil, fmt.Errorf("viewer file: %w", err)
	}

	filePath, err := s.resolveFilePath(ctx, entityType, key)
	if err != nil {
		return nil, fmt.Errorf("viewer file: %w", err)
	}
	if filePath == "" {
		return &FileResponse{Exists: false}, nil
	}

	return readScopedFile(s.projectRoot, filePath, "viewer file", false, s.authTokenFile)
}

// FileByPath reads an arbitrary file within the project root by its relative path.
// This is used for linked documents (related-docs) that are not entity spec files.
//
// Returns:
//   - FileResponse{Exists:false} (no error) when the file does not exist.
//   - SecurityError when the resolved path escapes projectRoot or is denied.
//   - FileTooLargeError when the file exceeds 2 MiB.
//   - FileResponse{Exists:true, Content:..., Path:relPath} on success.
func (s *ViewerService) FileByPath(ctx context.Context, filePath string) (*FileResponse, error) {
	_ = ctx
	return readScopedFile(s.projectRoot, filePath, "viewer file by path", true, s.authTokenFile)
}

// resolveFilePath retrieves the file_path stored on the entity.
// Returns empty string if the entity has no associated file.
func (s *ViewerService) resolveFilePath(ctx context.Context, entityType models.EntityType, key string) (string, error) {
	resolvers := map[models.EntityType]func(context.Context, string) (string, error){
		models.EntityTypeEpic:     s.resolveEpicFilePath,
		models.EntityTypeFeature:  s.resolveFeatureFilePath,
		models.EntityTypeTask:     s.resolveTaskFilePath,
		models.EntityTypeBug:      s.resolveOptionalBugPath,
		models.EntityTypeChange:   s.resolveOptionalChangePath,
		models.EntityTypeTechDebt: s.resolveOptionalTechDebtPath,
		models.EntityTypeQuestion: s.resolveOptionalQuestionPath,
	}
	resolve, ok := resolvers[entityType]
	if !ok {
		return "", fmt.Errorf("file read not supported for entity type %q", entityType)
	}
	return resolve(ctx, key)
}

func (s *ViewerService) resolveEpicFilePath(ctx context.Context, key string) (string, error) {
	e, err := s.findEpicByKey(ctx, key)
	if err != nil {
		return "", err
	}
	return derefFilePath(e.FilePath), nil
}

func (s *ViewerService) resolveFeatureFilePath(ctx context.Context, key string) (string, error) {
	f, err := s.featureRepo.GetByKey(ctx, key)
	if err != nil {
		return "", fmt.Errorf("failed to look up feature %q: %w", key, err)
	}
	return derefFilePath(f.FilePath), nil
}

func (s *ViewerService) resolveTaskFilePath(ctx context.Context, key string) (string, error) {
	t, err := s.taskRepo.GetByKey(ctx, key)
	if err != nil {
		return "", fmt.Errorf("failed to look up task %q: %w", key, err)
	}
	return derefFilePath(t.FilePath), nil
}

func derefFilePath(fp *string) string {
	if fp == nil {
		return ""
	}
	return *fp
}

func (s *ViewerService) resolveOptionalBugPath(ctx context.Context, key string) (string, error) {
	if s.bugListRepo == nil {
		return "", nil
	}
	b, err := s.bugListRepo.GetByKey(ctx, key)
	if err != nil {
		return "", fmt.Errorf("failed to look up bug %q: %w", key, err)
	}
	if b == nil {
		return "", nil
	}
	return derefFilePath(b.FilePath), nil
}

func (s *ViewerService) resolveOptionalChangePath(ctx context.Context, key string) (string, error) {
	if s.changeCardListRepo == nil {
		return "", nil
	}
	cc, err := s.changeCardListRepo.GetByKey(ctx, key)
	if err != nil {
		return "", fmt.Errorf("failed to look up change card %q: %w", key, err)
	}
	return derefFilePath(cc.FilePath), nil
}

func (s *ViewerService) resolveOptionalTechDebtPath(ctx context.Context, key string) (string, error) {
	if s.techDebtRepo == nil {
		return "", nil
	}
	td, err := s.techDebtRepo.GetByKey(ctx, key)
	if err != nil {
		return "", fmt.Errorf("failed to look up tech debt %q: %w", key, err)
	}
	if td == nil {
		return "", nil
	}
	return derefFilePath(td.FilePath), nil
}

func (s *ViewerService) resolveOptionalQuestionPath(ctx context.Context, key string) (string, error) {
	if s.questionRepo == nil {
		return "", nil
	}
	q, err := s.questionRepo.GetByKey(ctx, key)
	if err != nil {
		return "", fmt.Errorf("failed to look up question %q: %w", key, err)
	}
	if q == nil {
		return "", nil
	}
	return derefFilePath(q.FilePath), nil
}
