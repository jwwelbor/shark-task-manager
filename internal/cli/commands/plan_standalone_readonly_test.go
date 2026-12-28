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
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// b136Stop reports a native rework stop for one key.
type b136Stop string

func (s b136Stop) Evaluate(_ context.Context, _ models.EntityType, key string) (runner.ReworkStop, error) {
	return runner.ReworkStop{ShouldPause: key == string(s)}, nil
}

type b136Case struct {
	arg        string
	entityType models.EntityType
	start      string
	keys       []string
	held       string
	stopped    string
}

func b136Hold(held string) questionBlockerFunc {
	return func(_ context.Context, _ models.EntityType, key string) (*services.QuestionBlock, error) {
		if key == held {
			return &services.QuestionBlock{}, nil
		}
		return nil, nil
	}
}

// b136RunPlan drives the real `plan <collection>` command over entities that
// sit at an auto-advance start status. The transitioner records every real
// write; the batch prompt is empty for a lone result.
func b136RunPlan(t *testing.T, tc b136Case) (*keyedPlanTransitioner, []NextResponse, string) {
	t.Helper()
	store := &keyedPlanTransitioner{infos: map[string]*services.NextStatusInfo{}}
	layer := make([]services.StandalonePlanCandidate, 0, len(tc.keys))
	for _, key := range tc.keys {
		store.infos[key] = &services.NextStatusInfo{EntityType: tc.entityType, EntityKey: key, CurrentStatus: tc.start}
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
	if tc.stopped != "" {
		cache.reworkStop = b136Stop(tc.stopped)
	}
	originalPlanner, originalAdapters := planGetStandalonePlanner, nextNewAdapterCache
	t.Cleanup(func() { planGetStandalonePlanner, nextNewAdapterCache = originalPlanner, originalAdapters })
	planGetStandalonePlanner = func() standalonePlanner {
		return stubStandalonePlanner{plan: services.StandalonePlan{Layers: [][]services.StandalonePlanCandidate{layer}}}
	}
	nextNewAdapterCache = func(context.Context) (*nextAdapterCache, error) { return cache, nil }
	entities, prompt := b136Execute(t, tc.arg)
	return store, entities, prompt
}

func b136Execute(t *testing.T, arg string) ([]NextResponse, string) {
	t.Helper()
	cmd := newPlanCommand()
	cmd.SetContext(context.Background())
	var runErr error
	stdout := capturingOutput(func() { runErr = runPlan(cmd, []string{arg}) })
	require.NoError(t, runErr)
	var batch ParallelPlanResponse
	require.NoError(t, json.Unmarshal([]byte(stdout), &batch))
	if batch.Action == "parallel_dispatch" {
		return batch.Entities, batch.Prompt
	}
	var single NextResponse
	require.NoError(t, json.Unmarshal([]byte(stdout), &single))
	return []NextResponse{single}, ""
}

func TestB136_StandalonePlanPreviewsAutoHopWithoutWriting(t *testing.T) {
	cases := []b136Case{
		{arg: "bugs", entityType: models.EntityTypeBug, start: "draft", keys: []string{"B001"}},
		{arg: "change-cards", entityType: models.EntityTypeChange, start: "draft", keys: []string{"CC-001", "CC-002"}},
		{arg: "tech-debt", entityType: models.EntityTypeTechDebt, start: "identified", keys: []string{"TD-001"}},
	}
	for _, tc := range cases {
		t.Run(tc.arg, func(t *testing.T) {
			store, got, prompt := b136RunPlan(t, tc)

			assert.Empty(t, store.transitions, "a plan read must not transition entities")
			if len(tc.keys) > 1 {
				assert.Regexp(t, `run 'shark next <entity-key> --json'.*then claim`, prompt,
					"a preview is not a dispatch: keyed next must precede the claim")
				assert.Contains(t, prompt, "take its dispatch the same way and execute it sequentially",
					"the sequential choice needs keyed next too")
			}
			require.Len(t, got, len(tc.keys))
			for i, resp := range got {
				assert.Equal(t, tc.keys[i], resp.EntityKey)
				assert.Equal(t, "spawn_agent", resp.Action)
				assert.NotEqual(t, tc.start, resp.Status, "the preview still shows the next step")
				assert.Contains(t, resp.Prompt, "work "+resp.Status)
			}
		})
	}
}

// An open blocking Question or a native rework stop keeps its item out of the
// standalone selection.
func TestB136_StandalonePlanHonorsDispatchHoldsWithoutWriting(t *testing.T) {
	cases := map[string]b136Case{
		"question hold": {held: "B001"},
		"rework stop":   {stopped: "B001"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tc.arg, tc.entityType, tc.start = "bugs", models.EntityTypeBug, "draft"
			tc.keys = []string{"B001", "B002"}

			store, got, _ := b136RunPlan(t, tc)

			assert.Empty(t, store.transitions)
			require.Len(t, got, 1)
			assert.Equal(t, "B002", got[0].EntityKey)
		})
	}
}
