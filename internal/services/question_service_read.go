package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	questionrepo "github.com/jwwelbor/shark-task-manager/internal/repository/question"
)

// GetQuestion returns a canonical persisted Question.
func (s *QuestionService) GetQuestion(ctx context.Context, key string) (*models.Question, error) {
	question, err := s.repo.GetByKey(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("get question %s: %w", key, err)
	}
	return question, nil
}

// GetQuestionByID returns a persisted Question by its relationship source ID.
// It is a read-only seam for cross-cutting consumers such as QuestionBlocker.
func (s *QuestionService) GetQuestionByID(ctx context.Context, id int64) (*models.Question, error) {
	question, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get question %d: %w", id, err)
	}
	if question == nil {
		return nil, fmt.Errorf("get question %d: repository returned no question", id)
	}
	return question, nil
}

// ListQuestions returns a bounded Question page using the repository's finite
// filter contract.
func (s *QuestionService) ListQuestions(ctx context.Context, filter QuestionListFilter) ([]*models.Question, error) {
	questions, err := s.repo.List(ctx, questionrepo.QuestionListFilter{
		Status: filter.Status, Requester: filter.Requester, Blocking: filter.Blocking,
		Limit: filter.Limit, Offset: filter.Offset,
	})
	if err != nil {
		return nil, fmt.Errorf("list questions: %w", err)
	}
	return questions, nil
}

// ListOpenQuestionsByResponder returns the compact page for one exact current
// responder. Candidate status filtering is intentionally delegated to the
// bounded repository read; this service validates each persisted state before
// deriving identity, so claims or response text cannot influence selection.
func (s *QuestionService) ListOpenQuestionsByResponder(ctx context.Context, responder string, limit, offset int) ([]models.QuestionProjection, error) {
	if err := ValidateQuestionReadIdentity("responder", responder); err != nil {
		return nil, err
	}
	limit, err := normalizeQuestionReadPage(limit, offset)
	if err != nil {
		return nil, err
	}
	return s.collectOpenQuestionsByResponder(ctx, responder, limit, offset)
}

func (s *QuestionService) collectOpenQuestionsByResponder(ctx context.Context, responder string, limit, offset int) ([]models.QuestionProjection, error) {
	result := make([]models.QuestionProjection, 0, limit)
	candidateOffset, skipped := 0, offset
	for {
		questions, err := s.repo.ListOpenCandidates(ctx, limit, candidateOffset)
		if err != nil {
			return nil, fmt.Errorf("list open Questions for responder: %w", err)
		}
		for _, question := range questions {
			eligible, err := questionForResponder(question, responder)
			if err != nil {
				return nil, err
			}
			if !eligible {
				continue
			}
			if skipped > 0 {
				skipped--
				continue
			}
			result = append(result, models.ProjectQuestion(question))
			if len(result) == limit {
				return result, nil
			}
		}
		if len(questions) < limit {
			return result, nil
		}
		candidateOffset += len(questions)
	}
}

func questionForResponder(question *models.Question, responder string) (bool, error) {
	if question == nil {
		return false, errors.New("list open Questions for responder: repository returned a nil Question")
	}
	if question.Status != models.QuestionStatusOpen && question.Status != models.QuestionStatusAnswering {
		return false, nil
	}
	state, err := models.DecodeQuestionState(question.ContextData)
	if err != nil {
		return false, fmt.Errorf("list open Questions for responder: decode state for %s: %w", question.Key, err)
	}
	if state == nil {
		return false, fmt.Errorf("list open Questions for responder: Question workflow state is required for %s", question.Key)
	}
	return state.CurrentResponder() == responder, nil
}

// ListQuestionsBlocking returns the compact I-03 handoffs for direct,
// qualifying Question blockers of one non-Question target. Qualification is
// shared with QuestionBlocker so focused reads and dispatch preflight cannot
// disagree about source status, blocking flag, or Question state validity.
func (s *QuestionService) ListQuestionsBlocking(ctx context.Context, targetType models.EntityType, targetKey string, limit, offset int) ([]*QuestionBlock, error) {
	if targetType == models.EntityTypeQuestion {
		return nil, errors.New("list Questions blocking target: Question targets are not supported")
	}
	if s.focusedEdges == nil || s.focusedRegistry == nil {
		return nil, errors.New("list Questions blocking target: focused read dependencies are not configured")
	}
	limit, err := normalizeQuestionReadPage(limit, offset)
	if err != nil {
		return nil, err
	}
	repository, err := s.focusedRegistry.GetRepository(targetType)
	if err != nil {
		return nil, fmt.Errorf("list Questions blocking target: resolve %s: %w", targetType, err)
	}
	target, err := repository.GetByKey(ctx, targetKey)
	if err != nil {
		return nil, fmt.Errorf("list Questions blocking target: load %s: %w", targetKey, err)
	}
	if target == nil {
		return nil, errors.New("list Questions blocking target: target repository returned no entity")
	}
	return s.collectQuestionsBlocking(ctx, targetType, target.GetID(), limit, offset)
}

func (s *QuestionService) collectQuestionsBlocking(ctx context.Context, targetType models.EntityType, targetID int64, limit, offset int) ([]*QuestionBlock, error) {
	matches := make([]questionBlockMatch, 0, limit)
	edgeOffset, skipped := 0, offset
	for {
		edges, err := s.focusedEdges.GetIncomingPage(ctx, targetType, targetID, []models.EntityRelationshipType{models.EntityRelQuestionBlocks}, limit, edgeOffset)
		if err != nil {
			return nil, fmt.Errorf("list Questions blocking target: load direct edges: %w", err)
		}
		var pageErr error
		matches, skipped, pageErr = s.collectQuestionBlockPage(ctx, edges, matches, skipped, limit)
		if pageErr != nil {
			return nil, pageErr
		}
		if len(matches) == limit || len(edges) < limit {
			break
		}
		edgeOffset += len(edges)
	}
	sortQuestionBlockMatches(matches)
	blocks := make([]*QuestionBlock, 0, len(matches))
	for _, match := range matches {
		blocks = append(blocks, match.block)
	}
	return blocks, nil
}

func (s *QuestionService) collectQuestionBlockPage(ctx context.Context, edges []*models.EntityRelationship, matches []questionBlockMatch, skipped, limit int) ([]questionBlockMatch, int, error) {
	for _, edge := range edges {
		if !isQuestionBlockEdge(edge) {
			continue
		}
		block, err := s.questionBlockForEdge(ctx, edge)
		if err != nil {
			return nil, skipped, err
		}
		if block != nil {
			if skipped > 0 {
				skipped--
				continue
			}
			matches = append(matches, questionBlockMatch{edge: edge, block: block})
			if len(matches) == limit {
				break
			}
		}
	}
	return matches, skipped, nil
}

func (s *QuestionService) questionBlockForEdge(ctx context.Context, edge *models.EntityRelationship) (*QuestionBlock, error) {
	question, err := s.GetQuestionByID(ctx, edge.FromEntityID)
	if err != nil {
		return nil, fmt.Errorf("list Questions blocking target: load source Question %d: %w", edge.FromEntityID, err)
	}
	block, err := QualifyQuestionBlock(question)
	if err != nil {
		return nil, fmt.Errorf("list Questions blocking target: %w", err)
	}
	return block, nil
}

func isQuestionBlockEdge(edge *models.EntityRelationship) bool {
	return edge != nil && edge.RelationshipType == models.EntityRelQuestionBlocks && edge.FromEntityType == models.EntityTypeQuestion
}

// ReadQuestionFull returns the intentionally separate full projection only to
// the current responder or resolution owner. It performs no fallback to the
// persisted model and performs no writes.
func (s *QuestionService) ReadQuestionFull(ctx context.Context, key, actor string) (*models.QuestionFullProjection, error) {
	if err := ValidateQuestionReadIdentity("actor", actor); err != nil {
		return nil, err
	}
	question, err := s.GetQuestion(ctx, key)
	if err != nil {
		return nil, err
	}
	state, err := models.DecodeQuestionState(question.ContextData)
	if err != nil {
		return nil, fmt.Errorf("read full Question %s: decode state: %w", key, err)
	}
	if state == nil {
		return nil, fmt.Errorf("read full Question %s: Question workflow state is required", key)
	}
	if actor != state.CurrentResponder() && actor != state.ResolutionOwner {
		return nil, &QuestionFullReadDeniedError{Key: question.Key}
	}
	projection := models.ProjectQuestionFull(question, *state)
	return &projection, nil
}

// ValidateQuestionReadIdentity applies the finite identity contract shared by
// focused Question read transports and their service policy seam.
func ValidateQuestionReadIdentity(field, identity string) error {
	if err := models.ValidateQuestionBoundedText(field, identity, 1, 256); err != nil {
		return fmt.Errorf("Question read %s: %w", field, err)
	}
	return nil
}

func normalizeQuestionReadPage(limit, offset int) (int, error) {
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return 0, fmt.Errorf("Question read limit must be between 1 and 100, got %d", limit)
	}
	if offset < 0 {
		return 0, fmt.Errorf("Question read offset must be zero or greater, got %d", offset)
	}
	return limit, nil
}
