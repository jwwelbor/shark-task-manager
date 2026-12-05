package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// SetQuestionStatus is the narrow persistence seam used by the workflow
// adapter. It deliberately does not validate transition policy here.
func (s *QuestionService) SetQuestionStatus(ctx context.Context, key, status string) (*models.Question, error) {
	question, err := s.GetQuestion(ctx, key)
	if err != nil {
		return nil, err
	}
	next := models.QuestionStatus(strings.ToLower(strings.TrimSpace(status)))
	if next == "" {
		return nil, fmt.Errorf("question status cannot be empty")
	}
	if err := s.repo.UpdateStatus(ctx, question.ID, next); err != nil {
		return nil, fmt.Errorf("update question %s status: %w", key, err)
	}
	question.Status = next
	if err := indexEntityIfConfigured(ctx, s.searchIndexer, models.EntityTypeQuestion, question.ID); err != nil {
		return nil, err
	}
	return question, nil
}

// QuestionTransitionPolicyError identifies a target reserved for Question workflow commands.
type QuestionTransitionPolicyError struct{ Key, Source, Target string }

func (e *QuestionTransitionPolicyError) Error() string {
	return fmt.Sprintf("cannot transition question %s from %q to %q: use the Question workflow commands (respond/resolve/withdraw/supersede)", e.Key, e.Source, e.Target)
}

// ValidateQuestionTransitionTarget applies the same target restriction as a live transition.
func ValidateQuestionTransitionTarget(key, source, target string) error {
	if allowedQuestionTarget(strings.ToLower(strings.TrimSpace(target))) {
		return nil
	}
	return &QuestionTransitionPolicyError{Key: key, Source: source, Target: target}
}
