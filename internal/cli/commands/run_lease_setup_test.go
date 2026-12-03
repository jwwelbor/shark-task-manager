package commands

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB119LostLeaseCancelsCheckoutSetup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := &runInvocation{project: t.TempDir(), entityType: "feature", lease: &activeRunLease{ctx: ctx}}
	_, err := s.selectWorkingDir(s.activeContext(context.Background()), s.project)
	require.ErrorIs(t, err, context.Canceled, "a lost lease must cancel setup before launch")
}
