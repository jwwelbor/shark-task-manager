package runner

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/routing"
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
