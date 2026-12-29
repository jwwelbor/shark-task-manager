package runner

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

func TestTC06b_ClaudeEnvelope_MultiModelReportedModel(t *testing.T) {
	d := &ClaudeDispatcher{
		cmdFactory:   agyHelperCmd(t, nil, "fixture", launcherFixturePath(t, "claude", "success_multi_model.json"), "", "0"),
		lookPathFunc: successLookPath,
	}

	res, err := d.Dispatch(context.Background(), DispatchInput{
		EntityType: "task",
		Model:      "sonnet",
	})
	require.NoError(t, err)
	assert.Equal(t, "claude-sonnet-4-6", res.ReportedModel)
	require.NotNil(t, res.OutputTokens)
	assert.Equal(t, 1290, *res.OutputTokens)
	assert.Contains(t, res.Reply(), "RECOMMENDED OUTCOME: pass")
}

func TestTC06b_ClaudeEnvelope_TiedModelUsageFallsBackToRequested(t *testing.T) {
	d := &ClaudeDispatcher{
		cmdFactory:   agyHelperCmd(t, nil, "fixture", launcherFixturePath(t, "claude", "success_tied_model_usage.json"), "", "0"),
		lookPathFunc: successLookPath,
	}

	res, err := d.Dispatch(context.Background(), DispatchInput{
		EntityType: "task",
		Model:      "sonnet",
	})
	require.NoError(t, err)
	assert.Equal(t, "sonnet", res.ReportedModel)
	require.NotNil(t, res.OutputTokens)
	assert.Equal(t, 1000, *res.OutputTokens)
}

func TestTC06b_ClaudeEnvelope_AbsentModelUsageFallsBackToRequested(t *testing.T) {
	d := &ClaudeDispatcher{
		cmdFactory:   agyHelperCmd(t, nil, "fixture", launcherFixturePath(t, "claude", "success_absent_model_usage.json"), "", "0"),
		lookPathFunc: successLookPath,
	}

	res, err := d.Dispatch(context.Background(), DispatchInput{
		EntityType: "task",
		Model:      "sonnet",
	})
	require.NoError(t, err)
	assert.Equal(t, "sonnet", res.ReportedModel)
	require.NotNil(t, res.OutputTokens)
	assert.Equal(t, 300, *res.OutputTokens)
}

func TestTC06b_ClaudeEnvelope_ErrorEnvelopeRejectedStrictlyAndClassified(t *testing.T) {
	d := &ClaudeDispatcher{
		cmdFactory:   agyHelperCmd(t, nil, "fixture", launcherFixturePath(t, "claude", "quota_limit_zero_tokens.json"), "", "0"),
		lookPathFunc: successLookPath,
	}

	res, err := d.Dispatch(context.Background(), DispatchInput{
		EntityType: "task",
		Model:      "sonnet",
	})
	var envErr *InvalidProviderEnvelopeError
	require.ErrorAs(t, err, &envErr)
	require.NotNil(t, res)
	assert.Nil(t, res.WorkerReply)
	assert.Empty(t, res.ReportedModel)

	class, tokens := ClassifyClaude(res, err)
	assert.Equal(t, routing.FailureQuotaExhausted, class)
	require.NotNil(t, tokens)
	assert.Equal(t, 0, *tokens)
	assert.True(t, IsPreWorkFailure(class, tokens))
}

func TestTC06b_ClaudeEnvelope_ZeroAndAbsentOutputTokensDistinguished(t *testing.T) {
	rawZero := `{"type":"result","subtype":"success","is_error":false,"result":"ok","usage":{"output_tokens":0}}`
	dZero := &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", rawZero), lookPathFunc: successLookPath}
	resZero, err := dZero.Dispatch(context.Background(), DispatchInput{EntityType: "task", Model: "haiku"})
	require.NoError(t, err)
	require.NotNil(t, resZero.OutputTokens)
	assert.Equal(t, 0, *resZero.OutputTokens)
	assert.Equal(t, "haiku", resZero.ReportedModel)

	rawAbsent := `{"type":"result","subtype":"success","is_error":false,"result":"ok"}`
	dAbsent := &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", rawAbsent), lookPathFunc: successLookPath}
	resAbsent, err := dAbsent.Dispatch(context.Background(), DispatchInput{EntityType: "task", Model: "haiku"})
	require.NoError(t, err)
	assert.Nil(t, resAbsent.OutputTokens)
	assert.Equal(t, "haiku", resAbsent.ReportedModel)
}

func TestTC06b_DispatchResult_MetadataExcludedFromJSON(t *testing.T) {
	tokens := 42
	raw, err := json.Marshal(DispatchResult{
		ExitCode:      0,
		ReportedModel: "claude-sonnet-4-6",
		OutputTokens:  &tokens,
	})
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "ReportedModel")
	assert.NotContains(t, string(raw), "OutputTokens")
}

func TestTC06b_ClaudeEnvelope_ErrorPreservesReportedModel(t *testing.T) {
	cases := []struct {
		name, exitCode, raw, wantReported string
	}{
		{"nonzero exit preserves modelUsage winner", "1",
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_tokens":42},"modelUsage":{"claude-haiku-4-5":{"outputTokens":5},"claude-opus-4-6":{"outputTokens":42}}}`,
			"claude-opus-4-6"},
		{"exit 0 is_error preserves modelUsage winner", "0",
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_tokens":18},"modelUsage":{"claude-opus-4-6":{"outputTokens":18}}}`,
			"claude-opus-4-6"},
		{"nonzero exit falls back to top-level model when modelUsage absent", "1",
			`{"type":"result","subtype":"error_during_execution","is_error":true,"model":"claude-opus-4-6","result":"You've hit your weekly limit","usage":{"output_tokens":12}}`,
			"claude-opus-4-6"},
		{"nonzero exit tied modelUsage stays empty", "1",
			`{"type":"result","subtype":"error_during_execution","is_error":true,"model":"claude-opus-4-6","result":"You've hit your weekly limit","usage":{"output_tokens":20},"modelUsage":{"claude-haiku-4-5":{"outputTokens":10},"claude-opus-4-6":{"outputTokens":10}}}`,
			""},
		{"nonzero exit duplicate keys fail closed with empty reported model", "1",
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_tokens":42,"output_tokens":0},"modelUsage":{"claude-opus-4-6":{"outputTokens":42}}}`,
			""},
		{"nonzero exit unicode fold duplicate keys fail closed with empty reported model", "1",
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_tokens":42},"u\u017fage":{"output_tokens":0},"modelUsage":{"claude-opus-4-6":{"outputTokens":42}}}`,
			""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := &ClaudeDispatcher{
				cmdFactory:   agyHelperCmd(t, nil, "raw_exit", tc.raw, tc.exitCode),
				lookPathFunc: successLookPath,
			}
			res, err := d.Dispatch(context.Background(), DispatchInput{EntityType: "task", Model: "sonnet"})
			require.Error(t, err)
			require.NotNil(t, res)
			assert.Nil(t, res.WorkerReply)
			assert.Equal(t, tc.wantReported, res.ReportedModel)
		})
	}
}

func TestTC06b_ClaudeEnvelope_SuccessTopLevelModelWhenModelUsageAbsent(t *testing.T) {
	raw := `{"type":"result","subtype":"success","is_error":false,"model":"claude-opus-4-6","result":"done","usage":{"output_tokens":25}}`
	d := &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", raw), lookPathFunc: successLookPath}
	res, err := d.Dispatch(context.Background(), DispatchInput{EntityType: "task", Model: "sonnet"})
	require.NoError(t, err)
	assert.Equal(t, "claude-opus-4-6", res.ReportedModel)
}

func TestTC06b_ClaudeEnvelope_DuplicateNestedKeysRejected(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"duplicate top-level usage", `{"type":"result","subtype":"success","is_error":false,"result":"ok","usage":{"output_tokens":42},"usage":{"output_tokens":0}}`},
		{"duplicate nested output_tokens", `{"type":"result","subtype":"success","is_error":false,"result":"ok","usage":{"output_tokens":42,"output_tokens":0}}`},
		{"duplicate modelUsage key", `{"type":"result","subtype":"success","is_error":false,"result":"ok","modelUsage":{"claude-opus-4-6":{"outputTokens":42},"claude-opus-4-6":{"outputTokens":0}}}`},
		{"duplicate nested outputTokens", `{"type":"result","subtype":"success","is_error":false,"result":"ok","modelUsage":{"claude-opus-4-6":{"outputTokens":42,"outputTokens":0}}}`},
		{"unicode fold usage then long-s", `{"type":"result","subtype":"success","is_error":false,"result":"ok","usage":{"output_tokens":42},"u\u017fage":{"output_tokens":0}}`},
		{"unicode fold long-s then usage", `{"type":"result","subtype":"success","is_error":false,"result":"ok","u\u017fage":{"output_tokens":0},"usage":{"output_tokens":42}}`},
		{"unicode fold output_tokens then long-s", `{"type":"result","subtype":"success","is_error":false,"result":"ok","usage":{"output_tokens":42,"output_token\u017f":0}}`},
		{"unicode fold long-s then output_tokens", `{"type":"result","subtype":"success","is_error":false,"result":"ok","usage":{"output_token\u017f":0,"output_tokens":42}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := &ClaudeDispatcher{cmdFactory: helperCommand(t, "stdout", tc.raw), lookPathFunc: successLookPath}
			res, err := d.Dispatch(context.Background(), DispatchInput{EntityType: "task", Model: "sonnet"})
			var envErr *InvalidProviderEnvelopeError
			require.ErrorAs(t, err, &envErr)
			require.NotNil(t, res)
			assert.Nil(t, res.WorkerReply)
		})
	}
}

type authorTrackingStepRunRepo struct {
	*routeMockStepRunRepo
}

func (r *authorTrackingStepRunRepo) ListAuthorsForHierarchy(_ context.Context, entityType models.EntityType, entityKey string, independentOf []string) ([]routing.Author, error) {
	want := make(map[string]struct{}, len(independentOf))
	for _, ref := range independentOf {
		want[ref] = struct{}{}
	}
	var authors []routing.Author
	for _, row := range r.rows {
		if row.Result == models.StepRunResultPreworkFailed {
			continue
		}
		if row.EntityType != entityType || row.EntityKey != entityKey {
			continue
		}
		if _, ok := want[string(row.EntityType)+"."+row.Step]; !ok {
			continue
		}
		authors = append(authors, routing.Author{
			EntityType:     string(row.EntityType),
			EntityKey:      row.EntityKey,
			Step:           row.Step,
			Launcher:       row.Launcher,
			RequestedModel: row.RequestedModel,
			ReportedModel:  row.ReportedModel,
		})
	}
	return authors, nil
}

// TestTC06b_PartwayClaudeFailureAttributesAuthorUnderStrictIndependence verifies A1:
// when a development attempt requests sonnet but Claude actually runs opus and
// fails partway, step_runs preserves reported_model="claude-opus-4-6" so a
// subsequent strict-independence review excludes claude:opus and picks codex.
func TestTC06b_PartwayClaudeFailureAttributesAuthorUnderStrictIndependence(t *testing.T) {
	rawPartway := `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit","usage":{"output_tokens":42},"modelUsage":{"claude-opus-4-6":{"outputTokens":42}}}`
	repo := &authorTrackingStepRunRepo{routeMockStepRunRepo: newRouteMockStepRunRepo()}
	cfgJSON := `{"routing":{"classes":{"balanced":["claude:sonnet"],"deep":["claude:opus","codex:fixture-sol"]}}}`
	router := newTestRouteService(t, cfgJSON, repo)

	d := &ClaudeDispatcher{
		lookPathFunc: successLookPath,
		cmdFactory:   agyHelperCmd(t, nil, "raw_exit", rawPartway, "1"),
	}
	ctrl := ctlNewRunController(t, RunControllerDeps{
		Transitioner: onceStatefulTransitioner("development", map[string][]string{"development": {"code_review"}}),
		ActionSvc:    classActionSvc("balanced", "", nil),
		WorkflowSvc:  defaultWorkflowSvc(),
		Dispatchers:  map[string]AgentDispatcher{"claude": d},
		Router:       router,
	})

	runRes := ctlRun(t, ctrl, "T-E07-F46-001", RunOptions{EntityType: "task", MaxDispatches: 1})
	require.Equal(t, "failed", runRes.Outcome)
	require.Len(t, repo.rows, 1)
	assert.Equal(t, models.StepRunResultPartwayFailed, repo.rows[0].Result)
	assert.Equal(t, "sonnet", repo.rows[0].RequestedModel)
	assert.Equal(t, "claude-opus-4-6", repo.rows[0].ReportedModel)

	reviewAction := &config.OrchestratorAction{
		Action:        config.ActionSpawnAgent,
		AgentType:     "reviewer",
		Class:         "deep",
		IndependentOf: []string{"task.development"},
	}
	dec, err := router.Resolve(context.Background(), services.RouteRequest{
		EntityType: "task",
		EntityKey:  "T-E07-F46-001",
		Step:       "code_review",
		Action:     reviewAction,
	})
	require.NoError(t, err)
	require.Nil(t, dec.Block)
	assert.Equal(t, "codex:fixture-sol", dec.Chosen.String())
	assert.Equal(t, routing.IndependenceVerified, dec.Independence)
	require.Len(t, dec.Skipped, 1)
	assert.Equal(t, "claude:opus", dec.Skipped[0].Route.String())
	assert.Equal(t, routing.SkipReasonSameFamily, dec.Skipped[0].Reason)
}

func TestTC06b_ClaudeEnvelope_ObjectValuedTopLevelModelTolerated(t *testing.T) {
	zeroQuota := `{"type":"result","subtype":"error_during_execution","is_error":true,"api_error_status":429,"model":{"id":"x"},"result":"You've hit your weekly limit","usage":{"output_tokens":0}}`
	partwayValidUsage := `{"type":"result","subtype":"error_during_execution","is_error":true,"model":{"id":"x"},"result":"You've hit your weekly limit","usage":{"output_tokens":42},"modelUsage":{"claude-opus-4-6":{"outputTokens":42}}}`
	dupInModelObj := `{"type":"result","subtype":"error_during_execution","is_error":true,"model":{"id":"x","id":"y"},"result":"You've hit your weekly limit","usage":{"output_tokens":0}}`
	badUsageCounter := `{"type":"result","subtype":"error_during_execution","is_error":true,"model":{"id":"x"},"result":"You've hit your weekly limit","usage":{"output_tokens":"bad"}}`

	cases := []struct {
		name         string
		raw          string
		wantReported string
		wantClass    routing.FailureClass
		wantTokens   *int
		wantPreWork  bool
	}{
		{"zero-token quota with object model preserves prework fallback", zeroQuota, "", routing.FailureQuotaExhausted, testIntPtr(0), true},
		{"positive-token failure with object model preserves modelUsage attribution", partwayValidUsage, "claude-opus-4-6", routing.FailureQuotaExhausted, testIntPtr(42), false},
		{"duplicate keys inside object model still fail closed", dupInModelObj, "", routing.FailureUnrecognized, nil, false},
		{"malformed usage counter with object model still fails closed", badUsageCounter, "", routing.FailureUnrecognized, nil, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := &ClaudeDispatcher{
				cmdFactory:   agyHelperCmd(t, nil, "raw_exit", tc.raw, "1"),
				lookPathFunc: successLookPath,
			}
			res, err := d.Dispatch(context.Background(), DispatchInput{EntityType: "task", Model: "sonnet"})
			require.Error(t, err)
			require.NotNil(t, res)
			assert.Equal(t, tc.wantReported, res.ReportedModel)
			class, tokens := ClassifyClaude(res, err)
			assert.Equal(t, tc.wantClass, class)
			assert.Equal(t, tc.wantTokens, tokens)
			assert.Equal(t, tc.wantPreWork, IsPreWorkFailure(class, tokens))
		})
	}
}
