package note

import (
	"context"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

func TestCreateRejectionNoteWithTx_NilTxReturnsError(t *testing.T) {
	repo := NewEntityNoteRepository(nil)
	got, err := repo.CreateRejectionNoteWithTx(
		context.Background(),
		nil,
		models.EntityTypeTask,
		1,
		1,
		"in_review",
		"todo",
		"missing validation",
		"reviewer",
		nil,
	)
	require.Nil(t, got)
	require.Error(t, err)
	require.Contains(t, err.Error(), "transaction is required")
}
