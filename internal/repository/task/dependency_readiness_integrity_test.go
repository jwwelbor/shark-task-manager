package task

import (
	"context"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	planrepo "github.com/jwwelbor/shark-task-manager/internal/repository/planhierarchy"
	"github.com/stretchr/testify/require"
)

func TestMissingPrerequisiteFailsClosedInBothReadinessSources(t *testing.T) {
	for _, source := range []string{"legacy", "relationship", "null-json", "object-json"} {
		t.Run(source, func(t *testing.T) {
			ctx := context.Background()
			fixture := newSplitFixture(t, nil)
			child := fixture.task(t, "T-E91-F01-001", "child", "todo", 5, nil)
			switch source {
			case "legacy":
				_, err := fixture.db.Exec(`UPDATE tasks SET depends_on='["T-E91-F01-999"]' WHERE id=?`, child.ID)
				require.NoError(t, err)
			case "relationship":
				_, err := fixture.db.Exec(`INSERT INTO entity_relationships (from_entity_type,from_entity_id,to_entity_type,to_entity_id,relationship_type) VALUES ('task',?,'task',999999,'depends_on')`, child.ID)
				require.NoError(t, err)
			case "null-json":
				_, err := fixture.db.Exec(`UPDATE tasks SET depends_on='null' WHERE id=?`, child.ID)
				require.NoError(t, err)
			case "object-json":
				_, err := fixture.db.Exec(`UPDATE tasks SET depends_on='{"bad":"T-E91-F01-999"}' WHERE id=?`, child.ID)
				require.NoError(t, err)
			}
			_, err := fixture.repo.GetTaskDependencies(ctx, child.Key)
			require.Error(t, err)
			snapshot, err := planrepo.NewRepository(fixture.db).ReadDirectChildren(ctx, string(models.EntityTypeFeature), fixture.feat.Key, 0, time.Now())
			require.NoError(t, err)
			require.Len(t, snapshot.Children, 1)
			require.NotEmpty(t, snapshot.Children[0].Dependencies)
			require.Empty(t, snapshot.Children[0].Dependencies[0].Status)
		})
	}
}
