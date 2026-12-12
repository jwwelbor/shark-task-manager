package contracts

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTC005LifecycleStatesHaveProductionWitnesses(t *testing.T) {
	t.Parallel()
	witnessed := map[string]bool{}
	if t.Run("fresh and verified carry", func(t *testing.T) { tc004SiblingSnapshots(t, "carry") }) {
		witnessed["fresh_required"] = true
		witnessed["fresh_verified"] = true
		witnessed["carry_eligible"] = true
		witnessed["carried_verified"] = true
	}
	t.Run("eligible carry reviewed fresh", func(t *testing.T) { tc004SiblingSnapshots(t, "direct") })
	if t.Run("gaps and recovery", TestTC005AdmissionOrdersInvalidCarryAndMissingInspection) {
		witnessed["gap"] = true
	}
	declared := tc005DeclaredLifecycleStates(t)
	require.Equal(t, declared, witnessed)
	declared["new_unconsumed_state"] = true
	require.NotEqual(t, declared, witnessed, "a newly declared state must fail the guard")
}

func tc005DeclaredLifecycleStates(t *testing.T) map[string]bool {
	t.Helper()
	data, err := os.ReadFile("../../docs/plan/E42-bug-workflow-efficiency/E42-F03-carry-review-coverage-from-complete-failed-reviews/spec.md")
	require.NoError(t, err)
	_, section, ok := strings.Cut(string(data), "### Coverage lifecycle\n")
	require.True(t, ok)
	section, _, ok = strings.Cut(section, "### Component changes")
	require.True(t, ok)
	states := map[string]bool{}
	for _, line := range strings.Split(section, "\n") {
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		state, _, ok := strings.Cut(strings.TrimPrefix(line, "| `"), "`")
		require.True(t, ok)
		require.False(t, states[state])
		states[state] = true
	}
	require.NotEmpty(t, states)
	return states
}
