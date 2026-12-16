package gatepersist

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	testutil "github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// These tests deliberately use a real database (see
// kickback_identity_repository_test.go): the regression they guard is that a
// gate_result_v1 transition used to call the raw EntityService and silently
// skip every typed-service hook, which only a real persistence stack shows.

const typedTaskWorkflow = `version: "1.0"
start: draft
steps:
  draft:
    phase: planning
    action: advance_status
    outcomes: {pass: development}
  development:
    phase: development
    action: advance_status
    outcomes: {pass: completed, fail: draft, blocked: blocked}
  completed:
    progress_weight: 1.0
    phase: done
    action: archive
    terminal: true
  blocked:
    phase: blocked
    action: pause
    parking: true
`

const typedParentWorkflow = `version: "1.0"
start: active
steps:
  active:
    phase: development
    action: cascade
    outcomes: {pass: completed}
  completed:
    phase: done
    action: archive
    terminal: true
`

type recordingIndexer struct {
	mu      sync.Mutex
	indexed []int64
}

func (r *recordingIndexer) IndexEntity(_ context.Context, _ models.EntityType, id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.indexed = append(r.indexed, id)
	return nil
}

func (r *recordingIndexer) RemoveEntity(context.Context, models.EntityType, int64) error { return nil }

func (r *recordingIndexer) saw(id int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, got := range r.indexed {
		if got == id {
			return true
		}
	}
	return false
}

// typedRig wires production-shaped typed services behind an
// EntityServiceTransitioner whose registry is EMPTY, so any transition that
// reached the raw EntityService fallback would fail with "no repository".
type typedRig struct {
	db      *sql.DB
	gate    *EntityServiceTransitioner
	tasks   *services.TaskService
	indexer *recordingIndexer
	feature *models.Feature
	epic    *models.Epic
	repo    *repository.TaskRepository
}

func newTypedRig(t *testing.T) *typedRig {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(root, "workflow"), 0o700))
	for name, body := range map[string]string{"task.yaml": typedTaskWorkflow, "feature.yaml": typedParentWorkflow, "epic.yaml": typedParentWorkflow} {
		require.NoError(t, os.WriteFile(filepath.Join(root, "workflow", name), []byte(body), 0o600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte(`{"workflow_config": "workflow"}`), 0o600))
	config.ClearWorkflowCache()
	t.Cleanup(config.ClearWorkflowCache)
	wf := workflow.NewService(root)

	raw := testutil.NewIsolatedTestDB(t)
	db := repository.NewDB(raw)
	entity := services.NewEntityService(wf)
	entity.SetHistoryRepo(repository.NewEntityHistoryRepository(db))
	entity.SetNoteRepo(repository.NewEntityNoteRepository(db))
	rig := &typedRig{db: raw, indexer: &recordingIndexer{}, repo: repository.NewTaskRepository(db)}
	rig.tasks = services.NewTaskService(rig.repo, entity, nil)
	rig.tasks.SetAggregateMutationCoordinator(services.NewAggregateMutationCoordinator(repository.NewProgressMutationRepository(), wf))
	rig.tasks.SetSearchIndexer(rig.indexer)

	ctx := context.Background()
	rig.epic = &models.Epic{BaseEntity: models.BaseEntity{Key: "E01", Title: "Epic"}, Status: models.EpicStatusActive, Priority: models.PriorityMedium}
	require.NoError(t, repository.NewEpicRepository(db).Create(ctx, rig.epic))
	rig.feature = &models.Feature{BaseEntity: models.BaseEntity{Key: "E01-F01", Title: "Feature"}, EpicID: rig.epic.ID, Status: models.FeatureStatusActive}
	require.NoError(t, repository.NewFeatureRepository(db).Create(ctx, rig.feature))

	questions, err := services.NewQuestionService(repository.NewQuestionRepository(db))
	require.NoError(t, err)
	rig.gate = NewEntityServiceTransitioner(entity, services.NewEntityRegistry(), wf)
	rig.gate.SetTypedTransitioners(func(entityType models.EntityType) StatusTransitioner {
		switch entityType {
		case models.EntityTypeTask:
			return rig.tasks
		case models.EntityTypeQuestion:
			return questions
		}
		return nil
	})
	return rig
}

func (r *typedRig) createTask(t *testing.T, key, status string, dependsOn *string) *models.Task {
	t.Helper()
	task := &models.Task{BaseEntity: models.BaseEntity{Key: key, Title: key}, FeatureID: r.feature.ID, Status: models.TaskStatus(status), Priority: 5, DependsOn: dependsOn}
	require.NoError(t, r.repo.Create(context.Background(), task))
	return task
}

func (r *typedRig) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, r.db.QueryRow(query, args...).Scan(&n))
	return n
}

func (r *typedRig) status(t *testing.T, table string, id int64) string {
	t.Helper()
	var status string
	require.NoError(t, r.db.QueryRow(fmt.Sprintf("SELECT status FROM %s WHERE id=?", table), id).Scan(&status))
	return status
}

var gateGuard = TransitionGuard{SessionID: "s", Outcome: "pass"}

// A gate_result_v1 task completion must still unblock dependents (B117) and
// refresh the search index — hooks the raw EntityService path skipped.
func TestTransition_TaskCompletionUnblocksDependentAndIndexes(t *testing.T) {
	rig := newTypedRig(t)
	root := rig.createTask(t, "T-E01-F01-001", "development", nil)
	depends := `["T-E01-F01-001"]`
	dependent := rig.createTask(t, "T-E01-F01-002", "blocked", &depends)
	_, err := rig.db.Exec(`UPDATE tasks SET blocked_reason=?, blocked_at=CURRENT_TIMESTAMP WHERE id=?`, "Prerequisite task T-E01-F01-001 was reopened", dependent.ID)
	require.NoError(t, err)

	from, transitioned, err := rig.gate.Transition(context.Background(), models.EntityTypeTask, root.Key, "completed", "gate dev outcome pass", "agent", gateGuard)

	require.NoError(t, err)
	require.True(t, transitioned)
	require.Equal(t, "development", from)
	require.Equal(t, "completed", rig.status(t, "tasks", root.ID))
	require.Equal(t, "draft", rig.status(t, "tasks", dependent.ID), "dependent task auto-unblock (B117)")
	require.True(t, rig.indexer.saw(root.ID), "search index refreshed for the transitioned task")
}

// Completing a feature's last task through the gate must roll the feature and
// its epic up to completed (B125), as the typed TaskService does.
func TestTransition_LastTaskCompletionRollsUpFeatureAndEpic(t *testing.T) {
	rig := newTypedRig(t)
	task := rig.createTask(t, "T-E01-F01-001", "development", nil)

	_, transitioned, err := rig.gate.Transition(context.Background(), models.EntityTypeTask, task.Key, "completed", "gate dev outcome pass", "agent", gateGuard)

	require.NoError(t, err)
	require.True(t, transitioned)
	require.Equal(t, "completed", rig.status(t, "features", rig.feature.ID), "feature aggregate rollup (B125)")
	require.Equal(t, "completed", rig.status(t, "epics", rig.epic.ID), "epic aggregate rollup (B125)")
}

// The coordinator persists its own structured gate_result_v1 notes, so a
// backward gate transition must keep its reason in history but write no
// legacy `rejection` note. The direct typed call is the control proving the
// duplicate exists without SuppressRejectionNote.
func TestTransition_BackwardGateWritesNoLegacyRejectionNote(t *testing.T) {
	rig := newTypedRig(t)
	gated := rig.createTask(t, "T-E01-F01-001", "development", nil)
	direct := rig.createTask(t, "T-E01-F01-002", "development", nil)
	const reason = "gate dev outcome fail"

	_, err := rig.tasks.TransitionStatus(context.Background(), direct.Key, "draft", services.TransitionOptions{Reason: reason, Agent: "agent"})
	require.NoError(t, err)
	_, transitioned, err := rig.gate.Transition(context.Background(), models.EntityTypeTask, gated.Key, "draft", reason, "agent", gateGuard)
	require.NoError(t, err)
	require.True(t, transitioned)

	const notes = `SELECT COUNT(*) FROM entity_notes WHERE entity_type='task' AND entity_id=? AND note_type='rejection'`
	require.Equal(t, 1, rig.count(t, notes, direct.ID), "control: an unsuppressed backward transition writes a rejection note")
	require.Zero(t, rig.count(t, notes, gated.ID), "gate transition must not duplicate the coordinator's notes")
	require.Equal(t, "draft", rig.status(t, "tasks", gated.ID))
	require.Equal(t, 1, rig.count(t, `SELECT COUNT(*) FROM entity_history WHERE entity_type='task' AND entity_id=? AND (notes=? OR rejection_reason=?)`, gated.ID, reason, reason), "reason stays in entity_history")
	require.Equal(t, 1, rig.count(t, `SELECT COUNT(*) FROM task_history WHERE task_id=? AND notes=? AND rejection_reason IS NULL`, gated.ID, reason), "reason stays in task_history as a plain note")
}

// QuestionService.TransitionStatus refuses targets owned by the Question
// workflow commands; the raw EntityService path let a gate force them.
func TestTransition_QuestionTargetGuardApplies(t *testing.T) {
	rig := newTypedRig(t)
	questions, err := services.NewQuestionService(repository.NewQuestionRepository(repository.NewDB(rig.db)))
	require.NoError(t, err)
	question, err := questions.CreateQuestion(context.Background(), services.CreateQuestionInput{Title: "Q", Summary: "s", Requester: "r"})
	require.NoError(t, err)

	_, _, err = rig.gate.Transition(context.Background(), models.EntityTypeQuestion, question.Key, "ready_for_resolution", "gate outcome pass", "agent", gateGuard)

	var policy *services.QuestionTransitionPolicyError
	require.ErrorAs(t, err, &policy)
	require.Equal(t, 0, rig.count(t, `SELECT COUNT(*) FROM entity_history WHERE entity_type='question'`))
}
