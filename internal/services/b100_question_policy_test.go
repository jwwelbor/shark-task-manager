package services

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB100QuestionTargetPolicy(t *testing.T) {
	for _, target := range []string{"answering", " ANSWERING ", "archived"} {
		require.NoError(t, ValidateQuestionTransitionTarget("Q-1", "open", target))
	}
	err := ValidateQuestionTransitionTarget("Q-1", "open", "ready_for_resolution")
	var policy *QuestionTransitionPolicyError
	require.ErrorAs(t, err, &policy)
	require.Equal(t, "cannot transition question Q-1 from \"open\" to \"ready_for_resolution\": use the Question workflow commands (respond/resolve/withdraw/supersede)", err.Error())
}

func TestB100QuestionFallbackRejectsSourceBoundTransition(t *testing.T) {
	svc, err := NewQuestionService(&mockQuestionRepository{})
	require.NoError(t, err)
	_, err = svc.TransitionStatus(context.Background(), "Q001", "answering", TransitionOptions{ExpectedSource: "open"})
	require.ErrorContains(t, err, "source-bound transition requires the shared transition engine")
}
