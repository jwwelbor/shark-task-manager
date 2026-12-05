package server

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/require"
)

func TestB115MetadataDependencyClearRollsBackOnRelationshipFailure(t *testing.T) {
	f := newProgressCoherencyFixture(t, "active", "active", 0)
	root := insertProgressTask(t, f.db, f.featureID, "todo")
	other, err := f.db.Exec(`INSERT INTO tasks (feature_id,key,title,status,priority,agent_type) VALUES (?,'T-E01-F01-002','Other','todo',5,'general')`, f.featureID)
	require.NoError(t, err)
	otherID, err := other.LastInsertId()
	require.NoError(t, err)
	_, err = f.db.Exec(`UPDATE tasks SET depends_on='["T-E01-F01-002"]' WHERE id=?`, root)
	require.NoError(t, err)
	for _, edge := range []struct {
		from, to int64
		kind     string
	}{{root, otherID, "depends_on"}, {otherID, root, "depends_on"}, {root, otherID, "related_to"}} {
		_, err = f.db.Exec(`INSERT INTO entity_relationships (from_entity_type,from_entity_id,to_entity_type,to_entity_id,relationship_type) VALUES ('task',?,'task',?,?)`, edge.from, edge.to, edge.kind)
		require.NoError(t, err)
	}
	var originalTitle string
	require.NoError(t, f.db.QueryRow("SELECT title FROM tasks WHERE id=?", root).Scan(&originalTitle))
	_, err = f.db.Exec(`CREATE TRIGGER b115_clear_failure BEFORE DELETE ON entity_relationships WHEN OLD.relationship_type='depends_on' AND OLD.from_entity_id=(SELECT id FROM tasks WHERE key='T-E01-F01-001') BEGIN SELECT RAISE(ABORT, 'injected clear failure'); END`)
	require.NoError(t, err)
	attempts := 0
	f.services.TaskService.SetSearchIndexer(b117TaskIndexer(func(models.EntityType, int64) error { attempts++; return nil }))
	title := "edited title"
	result, err := f.services.TaskService.UpdateTask(context.Background(), "T-E01-F01-001", services.TaskUpdates{Title: &title, ClearDependsOn: true})
	require.ErrorContains(t, err, "injected clear failure")
	require.Nil(t, result)
	require.Zero(t, attempts)
	b115AssertMetadataClearState(t, f, root, originalTitle, `["T-E01-F01-002"]`, 3)
	_, err = f.db.Exec("DROP TRIGGER b115_clear_failure")
	require.NoError(t, err)
	result, err = f.services.TaskService.UpdateTask(context.Background(), "T-E01-F01-001", services.TaskUpdates{Title: &title, ClearDependsOn: true})
	require.NoError(t, err)
	require.Nil(t, result.DependsOn)
	b115AssertMetadataClearState(t, f, root, title, "", 2)
	require.Equal(t, 1, rowCount(t, f.db, "entity_relationships", "from_entity_id=? AND to_entity_id=? AND relationship_type='depends_on'", otherID, root))
	require.Equal(t, 1, rowCount(t, f.db, "entity_relationships", "from_entity_id=? AND to_entity_id=? AND relationship_type='related_to'", root, otherID))
	require.Equal(t, 1, attempts)
}

func b115AssertMetadataClearState(t *testing.T, f *progressCoherencyFixture, root int64, title, depends string, edges int) {
	t.Helper()
	var gotTitle string
	var gotDepends sql.NullString
	require.NoError(t, f.db.QueryRow("SELECT title, depends_on FROM tasks WHERE id=?", root).Scan(&gotTitle, &gotDepends))
	require.Equal(t, title, gotTitle)
	require.Equal(t, depends != "", gotDepends.Valid)
	if depends != "" {
		require.Equal(t, depends, gotDepends.String)
	}
	require.Equal(t, edges, rowCount(t, f.db, "entity_relationships", "1=1"))
	require.Zero(t, rowCount(t, f.db, "task_history", "1=1"))
	require.Zero(t, rowCount(t, f.db, "entity_history", "1=1"))
	require.Equal(t, 0.0, featureProgress(t, f.db, f.featureID))
}

func TestB115MetadataSetDependenciesPreservesRelationshipsAndRejectsMissing(t *testing.T) {
	for _, parallel := range []bool{false, true} {
		t.Run(fmt.Sprintf("parallel=%t", parallel), func(t *testing.T) { checkB115MetadataSetDependencies(t, parallel) })
	}
}

func checkB115MetadataSetDependencies(t *testing.T, parallel bool) {
	t.Helper()
	f := newProgressCoherencyFixture(t, "active", "active", 0)
	root := insertProgressTask(t, f.db, f.featureID, "todo")
	var others []int64
	for i := 2; i <= 3; i++ {
		created, err := f.db.Exec(`INSERT INTO tasks (feature_id,key,title,status,priority,agent_type) VALUES (?,?,'Other','todo',5,'general')`, f.featureID, fmt.Sprintf("T-E01-F01-%03d", i))
		require.NoError(t, err)
		id, err := created.LastInsertId()
		require.NoError(t, err)
		others = append(others, id)
	}
	_, err := f.db.Exec(`INSERT INTO entity_relationships (from_entity_type,from_entity_id,to_entity_type,to_entity_id,relationship_type) VALUES ('task',?,'task',?,'depends_on')`, root, others[0])
	require.NoError(t, err)
	attempts := 0
	f.services.TaskService.SetSearchIndexer(b117TaskIndexer(func(models.EntityType, int64) error { attempts++; return nil }))
	title, depends := "valid edit", `["T-E01-F01-003"]`
	result, err := f.services.TaskService.UpdateTask(context.Background(), "T-E01-F01-001", services.TaskUpdates{Title: &title, DependsOn: &depends, SkipResequence: parallel})
	require.NoError(t, err)
	require.Equal(t, &depends, result.DependsOn)
	b115AssertMetadataClearState(t, f, root, title, depends, 1)
	require.Equal(t, 1, rowCount(t, f.db, "entity_relationships", "from_entity_id=? AND to_entity_id=? AND relationship_type='depends_on'", root, others[0]))
	badTitle, missing := "must not persist", `["T-E01-F01-999"]`
	result, err = f.services.TaskService.UpdateTask(context.Background(), "T-E01-F01-001", services.TaskUpdates{Title: &badTitle, DependsOn: &missing, SkipResequence: parallel})
	require.Error(t, err)
	require.Nil(t, result)
	b115AssertMetadataClearState(t, f, root, title, depends, 1)
	require.Equal(t, 1, rowCount(t, f.db, "entity_relationships", "from_entity_id=? AND to_entity_id=? AND relationship_type='depends_on'", root, others[0]))
	require.Equal(t, 1, attempts)
}
