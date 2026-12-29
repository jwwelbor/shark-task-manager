// The Question responder handoff.

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

var errInvalidQuestionHandoff = errors.New("invalid Question response handoff")

// handleQuestionResponseHandoff is handleSpawnAgent's Question-specific
// success continuation, kept separate to keep handleSpawnAgent's own length
// down. The worker returns bounded data; the parent binds it to the actual
// entity, lease session, and routed responder, then persists it before the
// lease is released by run.go. Do not use the generic transition path here:
// a second responder must not run under the first responder's lease.
func (c *RunController) handleQuestionResponseHandoff(
	ctx context.Context, key, currentStatus string,
	action *config.PopulatedAction, vars map[string]string, opts RunOptions,
	result *RunResult, startTime time.Time,
	dispatchResult *DispatchResult,
) stageOutcome {
	refreshed, err := c.persistQuestionResponse(ctx, key, vars, opts, dispatchResult.Reply())
	if err != nil {
		stage := stageRun{key: key, status: currentStatus, opts: opts, result: result, startTime: startTime}
		out := stage.fail(ctx, "question_response_handoff", err.Error())
		if errors.Is(err, errInvalidQuestionHandoff) {
			out.failureClass = routing.FailureInvalidOutput
		}
		return out
	}
	result.StagesCompleted++
	emitStageComplete(ctx, opts.Observability, stageCompleteParams{
		EntityKey:  key,
		Status:     currentStatus,
		AgentType:  action.AgentType,
		Provider:   action.Provider,
		ExitCode:   dispatchResult.ExitCode,
		DurationMS: dispatchResult.Duration.Milliseconds(),
		NextStatus: refreshed.CurrentStatus,
		RunID:      opts.RunID,
	})
	return finishRun(result, refreshed.CurrentStatus, "completed", startTime)
}

// persistQuestionResponse binds the worker's response to the parent's entity,
// session and responder, persists it and re-reads the Question.
func (c *RunController) persistQuestionResponse(ctx context.Context, key string, vars map[string]string, opts RunOptions, stdout string) (*services.NextStatusInfo, error) {
	if c.questionResponses == nil {
		return nil, errors.New("Question response persister is not configured")
	}
	response, err := parseQuestionResponseHandoff(stdout)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidQuestionHandoff, err)
	}
	responder := strings.TrimSpace(vars["current_responder"])
	if responder == "" || opts.SessionID == "" {
		return nil, errors.New("Question response requires a routed responder and parent lease session")
	}
	response.Key = key
	response.SessionID = opts.SessionID
	response.Responder = responder
	if err := c.questionResponses.PersistQuestionResponse(ctx, response); err != nil {
		return nil, fmt.Errorf("persist Question response: %w", err)
	}

	refreshed, err := c.transitioner.GetNextStatus(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("refresh Question after response: %w", err)
	}
	return refreshed, nil
}

const questionResponseHandoffPrefix = "QUESTION_RESPONSE_JSON:"

// Question-entity handoff boundary: QUESTION_RESPONSE_JSON: is the current
// Question-entity worker handoff contract (routed via controller_spawn.go:75
// and parsed at controller_question.go:54 before generic result_contract
// dispatch, distinct from gate_result_v1). Do not adopt this line-scanned
// format for non-Question workflows.
//
// parseQuestionResponseHandoff accepts exactly one line of compact worker
// output. Keeping the marker line-oriented prevents surrounding explanation
// from becoming persistence input and leaves validation of all byte/content
// limits to QuestionService.
func parseQuestionResponseHandoff(stdout string) (QuestionResponseHandoff, error) {
	var found *QuestionResponseHandoff
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, questionResponseHandoffPrefix) {
			continue
		}
		if found != nil {
			return QuestionResponseHandoff{}, errors.New("Question worker emitted more than one response handoff")
		}
		var handoff QuestionResponseHandoff
		body := strings.TrimSpace(strings.TrimPrefix(line, questionResponseHandoffPrefix))
		if err := json.Unmarshal([]byte(body), &handoff); err != nil {
			return QuestionResponseHandoff{}, fmt.Errorf("invalid Question response handoff: %w", err)
		}
		if strings.TrimSpace(handoff.Summary) == "" || strings.TrimSpace(handoff.EvidencePointer) == "" {
			return QuestionResponseHandoff{}, errors.New("Question response handoff requires summary and evidence_pointer")
		}
		found = &handoff
	}
	if found == nil {
		return QuestionResponseHandoff{}, errors.New("Question worker did not emit QUESTION_RESPONSE_JSON handoff")
	}
	return *found, nil
}
