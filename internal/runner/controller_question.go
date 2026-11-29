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
)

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
	if c.questionResponses == nil {
		recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
			EntityKey: key,
			Status:    currentStatus,
			Phase:     "question_response_handoff",
			Error:     "Question response persister is not configured",
			RunID:     opts.RunID,
		})
		return stageOutcome{done: true}
	}
	response, err := parseQuestionResponseHandoff(dispatchResult.Stdout)
	if err != nil {
		recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
			EntityKey: key,
			Status:    currentStatus,
			Phase:     "question_response_handoff",
			Error:     err.Error(),
			RunID:     opts.RunID,
		})
		return stageOutcome{done: true}
	}
	responder := strings.TrimSpace(vars["current_responder"])
	if responder == "" || opts.SessionID == "" {
		recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
			EntityKey: key,
			Status:    currentStatus,
			Phase:     "question_response_handoff",
			Error:     "Question response requires a routed responder and parent lease session",
			RunID:     opts.RunID,
		})
		return stageOutcome{done: true}
	}
	response.Key = key
	response.SessionID = opts.SessionID
	response.Responder = responder
	if err := c.questionResponses.PersistQuestionResponse(ctx, response); err != nil {
		recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
			EntityKey: key,
			Status:    currentStatus,
			Phase:     "question_response_handoff",
			Error:     fmt.Sprintf("persist Question response: %v", err),
			RunID:     opts.RunID,
		})
		return stageOutcome{done: true}
	}

	refreshed, err := c.transitioner.GetNextStatus(ctx, key)
	if err != nil {
		recordStageFailure(ctx, opts, result, startTime, stageErrorParams{
			EntityKey: key,
			Status:    currentStatus,
			Phase:     "question_response_handoff",
			Error:     fmt.Sprintf("refresh Question after response: %v", err),
			RunID:     opts.RunID,
		})
		return stageOutcome{done: true}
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
	result.FinalStatus = refreshed.CurrentStatus
	result.Outcome = "completed"
	result.TotalDuration = time.Since(startTime)
	return stageOutcome{done: true}
}

const questionResponseHandoffPrefix = "QUESTION_RESPONSE_JSON:"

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
