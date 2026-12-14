package commands

import (
	"context"
	"testing"

	configworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnrichBugNextPromptAttachesComparisonHandoffOnlyOnCodeReview(t *testing.T) {
	t.Parallel()
	wf := configworkflow.DefaultBugWorkflow()
	plan := runner.ApprovedPlan{Pointer: "docs/plan/bugs/B001.repair-plan.md", Bytes: []byte("plan")}
	calls := 0
	cache := &nextAdapterCache{
		bugWorkflow: wf,
		approvedBugPlan: func(context.Context, string, string) (runner.ApprovedPlan, error) {
			return plan, nil
		},
		bugComparisonHandoff: func(context.Context, string, string, runner.ApprovedPlan) ([]string, error) {
			calls++
			return []string{"1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"}, nil
		},
	}
	strat := entityResolutionStrategy{mode: nextResolutionMode}

	devResp, err := enrichBugNextPrompt(context.Background(), cache, strat, NextResponse{
		EntityType: "bug", EntityKey: "B001", Status: "development", Prompt: "dev",
	})
	require.NoError(t, err)
	assert.Zero(t, calls)
	assert.Empty(t, devResp.ReviewPredecessorCommit)
	assert.Empty(t, devResp.ReviewAdditionalPredecessorCommits)

	taskResp, err := enrichBugNextPrompt(context.Background(), cache, strat, NextResponse{
		EntityType: "task", EntityKey: "E01-F01-001", Status: "code_review", Prompt: "task",
	})
	require.NoError(t, err)
	assert.Zero(t, calls)
	assert.Empty(t, taskResp.ReviewPredecessorCommit)

	revResp, err := enrichBugNextPrompt(context.Background(), cache, strat, NextResponse{
		EntityType: "bug", EntityKey: "B001", Status: "code_review", Prompt: "review",
	})
	require.NoError(t, err)
	assert.Equal(t, 1, calls)
	assert.Equal(t, "1111111111111111111111111111111111111111", revResp.ReviewPredecessorCommit)
	assert.Equal(t, []string{"2222222222222222222222222222222222222222"}, revResp.ReviewAdditionalPredecessorCommits)
	assert.Contains(t, revResp.Prompt, "REVIEW_PREDECESSOR_COMMIT=1111111111111111111111111111111111111111")
	assert.Contains(t, revResp.Prompt, "REVIEW_ADDITIONAL_PREDECESSOR_COMMITS=2222222222222222222222222222222222222222")

	zeroResp, err := enrichBugNextPrompt(context.Background(), &nextAdapterCache{
		bugWorkflow:          wf,
		approvedBugPlan:      cache.approvedBugPlan,
		bugComparisonHandoff: func(context.Context, string, string, runner.ApprovedPlan) ([]string, error) { return nil, nil },
	}, strat, NextResponse{EntityType: "bug", EntityKey: "B001", Status: "code_review", Prompt: "review"})
	require.NoError(t, err)
	assert.Empty(t, zeroResp.ReviewPredecessorCommit)
	assert.Contains(t, zeroResp.Prompt, "unset REVIEW_PREDECESSOR_COMMIT and REVIEW_ADDITIONAL_PREDECESSOR_COMMITS")
}
