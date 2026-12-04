package checkout

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB119WindowsMarkerBindingAndReuse(t *testing.T) {
	_, wt := repoWithWorktree(t)
	first, err := Bind(context.Background(), wt)
	require.NoError(t, err)
	second, err := Bind(context.Background(), wt)
	require.NoError(t, err)
	require.Equal(t, first, second)
}
