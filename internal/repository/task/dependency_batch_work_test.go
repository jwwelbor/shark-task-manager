package task

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/feature"
	"github.com/stretchr/testify/require"
	"modernc.org/sqlite"
)

type graphWorkCounts struct {
	candidateQueries, candidateRows, edgeQueries, edgeRows int
	failCandidates, failEdges, failSatisfaction            bool
	satisfactionRows, satisfactionQueries                  int
}
type graphWorkConnector struct {
	dsn    string
	counts *graphWorkCounts
}

func (c graphWorkConnector) Driver() driver.Driver { return &sqlite.Driver{} }
func (c graphWorkConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.Driver().Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return graphWorkConn{Conn: conn, counts: c.counts}, nil
}

type graphWorkConn struct {
	driver.Conn
	counts *graphWorkCounts
}

func (c graphWorkConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	return c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opts)
}
func (c graphWorkConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
}
func (c graphWorkConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.Conn.(driver.QueryerContext).QueryContext(ctx, query, args)
	if err != nil {
		return nil, err
	}
	var counter *int
	fail := false
	if strings.Contains(query, "FROM tasks\n\t\tWHERE feature_id IN") {
		c.counts.candidateQueries++
		counter = &c.counts.candidateRows
		fail = c.counts.failCandidates
	}
	if strings.Contains(query, "SELECT er.from_entity_id, er.to_entity_id FROM entity_relationships er") {
		c.counts.edgeQueries++
		counter = &c.counts.edgeRows
		fail = c.counts.failEdges
	}
	if strings.Contains(query, "SELECT t.status FROM entity_relationships er") {
		c.counts.satisfactionQueries++
		counter = &c.counts.satisfactionRows
		fail = c.counts.failSatisfaction
	}
	return &graphWorkRows{Rows: rows, counter: counter, fail: fail}, nil
}

type graphWorkRows struct {
	driver.Rows
	counter *int
	fail    bool
	seen    int
}

func (r *graphWorkRows) Next(values []driver.Value) error {
	if r.fail && r.seen == 1 {
		return errors.New("injected late graph iteration failure")
	}
	err := r.Rows.Next(values)
	if err == nil && r.counter != nil {
		*r.counter++
		r.seen++
	}
	return err
}

func TestFeatureBatchGraphReadsAreBoundedAcrossRoots(t *testing.T) {
	for _, roots := range []int{1, 8, 32} {
		t.Run(fmt.Sprintf("roots=%d", roots), func(t *testing.T) {
			fixture := newSplitFixture(t, nil)
			ctx := context.Background()
			transitions := make([]models.TaskStatusTransition, 0, roots)
			keys := make([]string, 0, roots)
			for i := 1; i <= roots; i++ {
				task := fixture.task(t, fmt.Sprintf("T-E91-F01-%03d", i), "root", "active", 5, nil)
				keys = append(keys, task.Key)
				transitions = append(transitions, models.TaskStatusTransition{TaskID: task.ID, TaskKey: task.Key, FeatureID: task.FeatureID, From: "active", To: "shipped"})
			}
			_, err := fixture.db.Exec(`UPDATE tasks SET status='shipped'`)
			require.NoError(t, err)
			var seq int
			var name, path string
			require.NoError(t, fixture.db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path))
			counts := &graphWorkCounts{}
			measured := sql.OpenDB(graphWorkConnector{dsn: path, counts: counts})
			t.Cleanup(func() { _ = measured.Close() })
			repo := NewTaskRepository(dbconn.NewDB(measured))
			tx, err := measured.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer func() { _ = tx.Rollback() }()
			mutation, err := repo.ApplyTaskDependencyTransitionsWithTx(ctx, tx, transitions, keys, models.TaskDependencyStatusPolicy{TerminalStatuses: []string{"shipped"}})
			require.NoError(t, err)
			require.Empty(t, mutation.Changes)
			require.Equal(t, 1, counts.candidateQueries)
			require.Equal(t, roots, counts.candidateRows)
			require.Equal(t, 1, counts.edgeQueries)
			require.Zero(t, counts.edgeRows)
		})
	}
}

func TestFeatureBatchGraphVisitsRelevantEdgesOnce(t *testing.T) {
	const count = 12
	fixture := newSplitFixture(t, nil)
	ctx := context.Background()
	var transitions []models.TaskStatusTransition
	var keys, expected []string
	for i := 1; i <= count; i++ {
		root := fixture.task(t, fmt.Sprintf("T-E91-F01-%03d", i), "root", "active", 5, nil)
		child := fixture.task(t, fmt.Sprintf("T-E91-F01-%03d", i+count), "child", "dependency_hold", 5, nil)
		linkDependency(t, fixture, child.ID, root.ID)
		setSelectionReason(t, fixture, child, stringPointer("Auto-blocked: waiting"))
		keys = append(keys, root.Key)
		expected = append(expected, child.Key)
		transitions = append(transitions, models.TaskStatusTransition{TaskID: root.ID, TaskKey: root.Key, FeatureID: root.FeatureID, From: "active", To: "shipped"})
	}
	for _, key := range keys {
		_, err := fixture.db.Exec(`UPDATE tasks SET status='shipped' WHERE key=?`, key)
		require.NoError(t, err)
	}
	var seq int
	var name, path string
	require.NoError(t, fixture.db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path))
	counts := &graphWorkCounts{}
	measured := sql.OpenDB(graphWorkConnector{dsn: path, counts: counts})
	t.Cleanup(func() { _ = measured.Close() })
	tx, err := measured.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	mutation, err := NewTaskRepository(dbconn.NewDB(measured)).ApplyTaskDependencyTransitionsWithTx(ctx, tx, transitions, keys, models.TaskDependencyStatusPolicy{TerminalStatuses: []string{"shipped"}, BlockedPhaseConfigured: true, BlockedStatuses: []string{"dependency_hold"}, UnblockedStatus: "queued"})
	require.NoError(t, err)
	require.Equal(t, expected, mutation.UnblockedKeys)
	require.Len(t, mutation.Changes, count)
	require.Equal(t, 1, counts.candidateQueries)
	require.Equal(t, count*2, counts.candidateRows)
	require.Equal(t, 1, counts.edgeQueries)
	require.Equal(t, count, counts.edgeRows)
}

func TestFeatureBatchLateGraphReadFailureRollsBack(t *testing.T) {
	for _, source := range []string{"candidates", "edges"} {
		t.Run(source, func(t *testing.T) {
			fixture := newSplitFixture(t, nil)
			ctx := context.Background()
			root := fixture.task(t, "T-E91-F01-001", "root", "active", 5, nil)
			child := fixture.task(t, "T-E91-F01-002", "child", "dependency_hold", 5, nil)
			linkDependency(t, fixture, child.ID, root.ID)
			setSelectionReason(t, fixture, child, stringPointer("Auto-blocked: waiting"))
			var seq int
			var name, path string
			require.NoError(t, fixture.db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path))
			counts := &graphWorkCounts{failCandidates: source == "candidates", failEdges: source == "edges"}
			measured := sql.OpenDB(graphWorkConnector{dsn: path, counts: counts})
			t.Cleanup(func() { _ = measured.Close() })
			tx, err := measured.BeginTx(ctx, nil)
			require.NoError(t, err)
			_, err = tx.ExecContext(ctx, `UPDATE tasks SET status='shipped' WHERE id=?`, root.ID)
			require.NoError(t, err)
			_, err = NewTaskRepository(dbconn.NewDB(measured)).ApplyTaskDependencyTransitionsWithTx(ctx, tx, []models.TaskStatusTransition{{TaskID: root.ID, TaskKey: root.Key, FeatureID: root.FeatureID, From: "active", To: "shipped"}}, []string{root.Key}, models.TaskDependencyStatusPolicy{TerminalStatuses: []string{"shipped"}, BlockedPhaseConfigured: true, BlockedStatuses: []string{"dependency_hold"}})
			require.ErrorContains(t, err, "injected late graph iteration failure")
			require.NoError(t, tx.Rollback())
			require.Equal(t, models.TaskStatus("active"), selectionSnapshots(t, fixture, root)[0].Status)
			require.Equal(t, models.TaskStatus("dependency_hold"), selectionSnapshots(t, fixture, child)[0].Status)
			requireNoSelectionHistory(t, fixture, root, child)
		})
	}
}

func TestLatePrerequisiteReadFailureRollsBackTransitionAndBatch(t *testing.T) {
	for _, batch := range []bool{false, true} {
		t.Run(fmt.Sprintf("batch=%v", batch), func(t *testing.T) {
			fixture := newSplitFixture(t, nil)
			ctx := context.Background()
			root := fixture.task(t, "T-E91-F01-001", "root", "active", 5, nil)
			other := fixture.task(t, "T-E91-F01-002", "other", "shipped", 5, nil)
			child := fixture.task(t, "T-E91-F01-003", "child", "dependency_hold", 5, nil)
			linkDependency(t, fixture, child.ID, root.ID)
			linkDependency(t, fixture, child.ID, other.ID)
			setSelectionReason(t, fixture, child, stringPointer("Auto-blocked: waiting"))
			var seq int
			var name, path string
			require.NoError(t, fixture.db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path))
			counts := &graphWorkCounts{failSatisfaction: true}
			measured := sql.OpenDB(graphWorkConnector{dsn: path, counts: counts})
			t.Cleanup(func() { _ = measured.Close() })
			repo := NewTaskRepository(dbconn.NewDB(measured))
			policy := models.TaskDependencyStatusPolicy{TerminalStatuses: []string{"shipped"}, BlockedPhaseConfigured: true, BlockedStatuses: []string{"dependency_hold"}}
			var err error
			if batch {
				var tx *sql.Tx
				tx, err = measured.BeginTx(ctx, nil)
				require.NoError(t, err)
				_, err = tx.ExecContext(ctx, `UPDATE tasks SET status='shipped' WHERE id=?`, root.ID)
				require.NoError(t, err)
				_, err = repo.ApplyTaskDependencyTransitionsWithTx(ctx, tx, []models.TaskStatusTransition{{TaskID: root.ID, TaskKey: root.Key, FeatureID: root.FeatureID, From: "active", To: "shipped"}}, []string{root.Key}, policy)
				require.ErrorContains(t, err, "injected late graph iteration failure")
				require.NoError(t, tx.Rollback())
			} else {
				_, err = repo.StatusUpdateRaw(ctx, models.StatusUpdateParams{TaskID: root.ID, TaskKey: root.Key, OldStatus: "active", NewStatus: "shipped", TerminalStatuses: policy.TerminalStatuses, BlockedStatuses: policy.BlockedStatuses, BlockedPhaseConfigured: true})
				require.ErrorContains(t, err, "injected late graph iteration failure")
			}
			require.Equal(t, 1, counts.satisfactionRows)
			require.Equal(t, models.TaskStatus("active"), selectionSnapshots(t, fixture, root)[0].Status)
			require.Equal(t, models.TaskStatus("dependency_hold"), selectionSnapshots(t, fixture, child)[0].Status)
			requireNoSelectionHistory(t, fixture, root, child)
		})
	}
}

func TestFeatureBatchOverlappingRootsVisitEachDownstreamEdgeOnce(t *testing.T) {
	for _, roots := range []int{1, 8, 32} {
		t.Run(fmt.Sprintf("roots=%d", roots), func(t *testing.T) {
			fixture := newSplitFixture(t, nil)
			ctx := context.Background()
			const chain = 12
			var transitions []models.TaskStatusTransition
			var keys []string
			var rootTasks []*models.Task
			for i := 1; i <= roots; i++ {
				root := fixture.task(t, fmt.Sprintf("T-E91-F01-%03d", i), "root", "shipped", 5, nil)
				rootTasks = append(rootTasks, root)
				keys = append(keys, root.Key)
				transitions = append(transitions, models.TaskStatusTransition{TaskID: root.ID, TaskKey: root.Key, FeatureID: root.FeatureID, From: "shipped", To: "completed"})
			}
			other := &models.Feature{BaseEntity: models.BaseEntity{Key: "E91-F02", Title: "Other"}, EpicID: fixture.feat.EpicID, Status: models.FeatureStatusActive}
			require.NoError(t, feature.NewFeatureRepository(fixture.db).Create(ctx, other))
			var tasks []*models.Task
			for i := 1; i <= chain; i++ {
				child := &models.Task{BaseEntity: models.BaseEntity{Key: fmt.Sprintf("T-E91-F02-%03d", i), Title: "child"}, FeatureID: other.ID, Status: "active", Priority: 5}
				require.NoError(t, fixture.repo.Create(ctx, child))
				tasks = append(tasks, child)
				if i > 1 {
					linkDependency(t, fixture, child.ID, tasks[i-2].ID)
				}
			}
			for _, root := range rootTasks {
				linkDependency(t, fixture, tasks[0].ID, root.ID)
			}
			tx, err := fixture.db.BeginTxContext(ctx)
			require.NoError(t, err)
			defer func() { _ = tx.Rollback() }()
			for _, root := range rootTasks {
				_, err = tx.Exec(`UPDATE tasks SET status='completed' WHERE id=?`, root.ID)
				require.NoError(t, err)
			}
			graph, err := loadDependencyGraph(ctx, tx, rootTasks[0].Key)
			require.NoError(t, err)
			mutation, err := fixture.repo.applyBatchDependencyGraph(ctx, tx, graph, transitions, keys, configuredSelectionPolicy())
			require.NoError(t, err)
			require.Len(t, mutation.Changes, chain)
			require.Equal(t, roots+chain-1, graph.examinedEdges)
			require.NoError(t, tx.Commit())
			for _, child := range tasks {
				snapshot := selectionSnapshots(t, fixture, child)[0]
				requireDependencyHold(t, fixture, child, snapshot, "dependency_hold", "Prerequisite task T-E91-F01-001 was reopened")
			}
		})
	}
}

func TestFeatureBatchChecksSharedUnsatisfiedDependentOnce(t *testing.T) {
	for _, roots := range []int{1, 8, 32} {
		t.Run(fmt.Sprintf("roots=%d", roots), func(t *testing.T) {
			fixture := newSplitFixture(t, nil)
			ctx := context.Background()
			var transitions []models.TaskStatusTransition
			var keys []string
			var tasks []*models.Task
			for i := 1; i <= roots; i++ {
				root := fixture.task(t, fmt.Sprintf("T-E91-F01-%03d", i), "root", "active", 5, nil)
				tasks = append(tasks, root)
				keys = append(keys, root.Key)
				transitions = append(transitions, models.TaskStatusTransition{TaskID: root.ID, TaskKey: root.Key, FeatureID: root.FeatureID, From: "active", To: "shipped"})
			}
			other := &models.Feature{BaseEntity: models.BaseEntity{Key: "E91-F02", Title: "Other"}, EpicID: fixture.feat.EpicID, Status: models.FeatureStatusActive}
			require.NoError(t, feature.NewFeatureRepository(fixture.db).Create(ctx, other))
			held := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E91-F02-001", Title: "held"}, FeatureID: other.ID, Status: "dependency_hold", Priority: 5}
			require.NoError(t, fixture.repo.Create(ctx, held))
			setSelectionReason(t, fixture, held, stringPointer("Auto-blocked: waiting"))
			blocker := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E91-F02-002", Title: "active prerequisite"}, FeatureID: other.ID, Status: "active", Priority: 5}
			require.NoError(t, fixture.repo.Create(ctx, blocker))
			for _, root := range tasks {
				linkDependency(t, fixture, held.ID, root.ID)
			}
			linkDependency(t, fixture, held.ID, blocker.ID)
			for _, root := range tasks {
				_, err := fixture.db.Exec(`UPDATE tasks SET status='shipped' WHERE id=?`, root.ID)
				require.NoError(t, err)
			}
			var seq int
			var name, path string
			require.NoError(t, fixture.db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path))
			counts := &graphWorkCounts{}
			measured := sql.OpenDB(graphWorkConnector{dsn: path, counts: counts})
			t.Cleanup(func() { _ = measured.Close() })
			tx, err := measured.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer func() { _ = tx.Rollback() }()
			mutation, err := NewTaskRepository(dbconn.NewDB(measured)).ApplyTaskDependencyTransitionsWithTx(ctx, tx, transitions, keys, models.TaskDependencyStatusPolicy{TerminalStatuses: []string{"shipped"}, BlockedPhaseConfigured: true, BlockedStatuses: []string{"dependency_hold"}})
			require.NoError(t, err)
			require.Empty(t, mutation.Changes)
			require.Equal(t, 1, counts.satisfactionQueries)
			require.Equal(t, roots+1, counts.satisfactionRows)
		})
	}
}
