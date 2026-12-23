package contracts

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// B105: `feature complete` and `epic complete` may not skip the remaining
// workflow steps, from a working step or a parking step. --force still can.
func TestB105CompleteFollowsTheWorkflow(t *testing.T) {
	p := newB091Project(t, b091Binary(t))

	t.Run("feature_without_tasks", func(t *testing.T) {
		p := p.in(t)
		for _, status := range []string{"development", "on_hold"} {
			p.place("E01-F01", status)
			b105Rejected(p, "feature", "E01-F01", status)
		}
		p.ok("feature", "complete", "E01-F01", "--force")
		require.Equal(t, "completed", p.status("E01-F01"))
	})
	t.Run("epic_with_finished_tasks", func(t *testing.T) {
		p := p.in(t)
		p.place("E01-F01", "completed")
		p.place(p.task(), "completed")
		for _, status := range []string{"active", "blocked"} {
			p.place("E01", status)
			b105Rejected(p, "epic", "E01", status)
		}
		p.ok("epic", "complete", "E01", "--force")
		require.Equal(t, "completed", p.status("E01"))
	})
}

func b105Rejected(p *b091Project, entity, key, status string) {
	p.t.Helper()
	result := p.exec(nil, "", entity, "complete", key)
	require.NotZero(p.t, result.code, result.out)
	require.Contains(p.t, result.out, `cannot be completed from "`+status+`"`)
	require.Equal(p.t, status, p.status(key))
}
