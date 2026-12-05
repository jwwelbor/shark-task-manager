package services

import (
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
