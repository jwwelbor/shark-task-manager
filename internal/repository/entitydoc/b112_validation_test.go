package entitydoc

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/stretchr/testify/require"
)

type b112FailingConnector struct {
	attempts int
	err      error
}

func (c *b112FailingConnector) Connect(context.Context) (driver.Conn, error) {
	c.attempts++
	return nil, c.err
}

func (c *b112FailingConnector) Driver() driver.Driver { return b112FailingDriver{} }

type b112FailingDriver struct{}

func (b112FailingDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("unexpected driver open")
}

func TestB112UnlinkValidatesBeforeStorage(t *testing.T) {
	storageErr := errors.New("injected storage failure")
	connector := &b112FailingConnector{err: storageErr}
	database := sql.OpenDB(connector)
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	repo := NewEntityDocumentRepository(dbconn.NewDB(database))
	cases := []struct {
		name string
		kind models.EntityType
		id   int64
		want string
	}{
		{"invalid type", "project", 452, `invalid entity type: "project"`},
		{"zero id", models.EntityTypeTask, 0, "entity_id must be positive, got 0"},
		{"negative id", models.EntityTypeTask, -1, "entity_id must be positive, got -1"},
		{"type first", "project", 0, `invalid entity type: "project"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.EqualError(t, repo.Unlink(context.Background(), tc.kind, tc.id, 563), tc.want)
			require.Zero(t, connector.attempts)
		})
	}
	err := repo.Unlink(context.Background(), models.EntityTypeTask, 452, 563)
	requireUnlinkError(t, err, storageErr, unlinkBeginPrefix+storageErr.Error())
	require.Equal(t, 1, connector.attempts)
}
