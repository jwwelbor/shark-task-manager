// B136: `shark plan bugs|change-cards|tech-debt` is a read. Its automatic hops
// are previews that never reach the writer, while keyed next's dispatch holds
// still apply.
package commands

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config/action"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// b136Store is a transitioner whose writes are observable: a real write moves
// the stored status and is recorded.
type b136Store struct {
	entityType models.EntityType
	status     map[string]string
	writes     []string
}

func (s *b136Store) GetNextStatus(_ context.Context, key string) (*services.NextStatusInfo, error) {
	return &services.NextStatusInfo{EntityType: s.entityType, EntityKey: key, CurrentStatus: s.status[key]}, nil
}

func (s *b136Store) TransitionStatus(_ context.Context, key, target string, _ services.TransitionOptions) (*services.TransitionResult, error) {
	s.writes = append(s.writes, key+"->"+target)
	s.status[key] = target
	return &services.TransitionResult{EntityKey: key, ToStatus: target, Transitioned: true}, nil
}

type b136Hold string

func (h b136Hold) Check(_ context.Context, _ models.EntityType, key string) (*services.QuestionBlock, error) {
	if key == string(h) {
		return &services.QuestionBlock{}, nil
	}
	return nil, nil
}

type b136Case struct {
	arg        string
	entityType models.EntityType
	start      string
	keys       []string
	held       string
}

// b136RunPlan drives the real `plan <collection>` command over entities that
// sit at an auto-advance start status.
func b136RunPlan(t *testing.T, tc b136Case) (*b136Store, []NextResponse) {
	t.Helper()
	store := &b136Store{entityType: tc.entityType, status: map[string]string{}}
	layer := make([]services.StandalonePlanCandidate, 0, len(tc.keys))
	for _, key := range tc.keys {
		store.status[key] = tc.start
		layer = append(layer, services.StandalonePlanCandidate{Key: key, EntityType: tc.entityType})
	}
	actions := &action.MockActionService{
		GetStatusActionPopulatedFunc: func(_ context.Context, status string, _ map[string]string) (*action.PopulatedAction, error) {
			if status == tc.start {
				return &action.PopulatedAction{Action: "advance_status", Instruction: "go"}, nil
			}
			return &action.PopulatedAction{Action: "spawn_agent", AgentType: "test-worker", Instruction: "work " + status}, nil
		},
	}
	cache := &nextAdapterCache{
		entries: map[string]*nextAdapters{string(tc.entityType): {
			transitioner: store, generator: fixedNextPlaceholders{vars: map[string]string{}}, actionSvc: actions,
		}},
		actionSvcRoot: actions,
	}
	if tc.held != "" {
		cache.questionBlocker = b136Hold(tc.held)
	}
	originalPlanner, originalAdapters := planGetStandalonePlanner, nextNewAdapterCache
	t.Cleanup(func() { planGetStandalonePlanner, nextNewAdapterCache = originalPlanner, originalAdapters })
	planGetStandalonePlanner = func() standalonePlanner {
		return stubStandalonePlanner{plan: services.StandalonePlan{Layers: [][]services.StandalonePlanCandidate{layer}}}
	}
	nextNewAdapterCache = func(context.Context) (*nextAdapterCache, error) { return cache, nil }
	return store, b136Execute(t, tc.arg)
}

func b136Execute(t *testing.T, arg string) []NextResponse {
	t.Helper()
	cmd := newPlanCommand()
	cmd.SetContext(context.Background())
	var runErr error
	stdout := capturingOutput(func() { runErr = runPlan(cmd, []string{arg}) })
	require.NoError(t, runErr)
	var batch ParallelPlanResponse
	require.NoError(t, json.Unmarshal([]byte(stdout), &batch))
	if batch.Action == "parallel_dispatch" {
		return batch.Entities
	}
	var single NextResponse
	require.NoError(t, json.Unmarshal([]byte(stdout), &single))
	return []NextResponse{single}
}

func TestB136_StandalonePlanPreviewsAutoHopWithoutWriting(t *testing.T) {
	cases := []b136Case{
		{arg: "bugs", entityType: models.EntityTypeBug, start: "draft", keys: []string{"B001"}},
		{arg: "change-cards", entityType: models.EntityTypeChange, start: "draft", keys: []string{"CC-001", "CC-002"}},
		{arg: "tech-debt", entityType: models.EntityTypeTechDebt, start: "identified", keys: []string{"TD-001"}},
	}
	for _, tc := range cases {
		t.Run(tc.arg, func(t *testing.T) {
			store, got := b136RunPlan(t, tc)

			assert.Empty(t, store.writes, "a plan read must not transition entities")
			require.Len(t, got, len(tc.keys))
			for i, resp := range got {
				assert.Equal(t, tc.keys[i], resp.EntityKey)
				assert.Equal(t, "spawn_agent", resp.Action)
				assert.NotEqual(t, tc.start, resp.Status, "the preview still shows the next step")
				assert.Contains(t, resp.Prompt, "work "+resp.Status)
				assert.Equal(t, tc.start, store.status[tc.keys[i]])
			}
		})
	}
}

// An open blocking Question keeps its item out of the standalone selection.
func TestB136_StandalonePlanHonorsQuestionHoldWithoutWriting(t *testing.T) {
	store, got := b136RunPlan(t, b136Case{
		arg: "bugs", entityType: models.EntityTypeBug, start: "draft",
		keys: []string{"B001", "B002"}, held: "B001",
	})

	assert.Empty(t, store.writes)
	require.Len(t, got, 1)
	assert.Equal(t, "B002", got[0].EntityKey)
}
