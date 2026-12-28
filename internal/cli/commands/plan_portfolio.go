// Bare `shark plan`: epic-only portfolio selection.

package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// PortfolioPlanCandidate is the bounded epic projection returned by bare
// `shark plan`. It deliberately contains no dispatch action or worker prompt.
type PortfolioPlanCandidate struct {
	EntityKey     string  `json:"entity_key"`
	EntityType    string  `json:"entity_type"`
	Title         string  `json:"title"`
	Status        string  `json:"status"`
	Priority      string  `json:"priority"`
	BusinessValue *string `json:"business_value,omitempty"`
}

// PortfolioPlanSelectionResponse is the root-selection contract returned by
// bare `shark plan`.
type PortfolioPlanSelectionResponse struct {
	Mode              string                    `json:"mode"`
	Action            string                    `json:"action"`
	SelectionReason   string                    `json:"selection_reason,omitempty"`
	Entity            *PortfolioPlanCandidate   `json:"entity,omitempty"`
	ParallelExecution string                    `json:"parallel_execution,omitempty"`
	Entities          []PortfolioPlanCandidate  `json:"entities,omitempty"`
	Reason            string                    `json:"reason,omitempty"`
	Warnings          []models.PortfolioWarning `json:"warnings,omitempty"`
}

func runPortfolioPlan(ctx context.Context, cmd *cobra.Command, span trace.Span, maxParallelItems int) error {
	advice, err := planGetPortfolioAdvisor().Advise(ctx)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return fmt.Errorf("failed to get portfolio advice: %w", err)
	}
	if advice == nil {
		err := errors.New("portfolio advisor returned no advice")
		span.SetStatus(codes.Error, err.Error())
		return err
	}

	plan := planGetPortfolioPlanner().Plan(advice)
	response := buildPortfolioPlanSelection(advice, plan, maxParallelItems)
	span.SetAttributes(
		attribute.String("mode", response.Mode),
		attribute.String("action", response.Action),
		attribute.Int("portfolio.candidate_count", portfolioPlanSelectionCandidateCount(response)),
		attribute.Int("portfolio.warning_count", len(response.Warnings)),
		attribute.Bool("portfolio.evidence_complete", advice.EvidenceComplete),
	)
	if err := outputPortfolioPlanSelectionJSON(cmd, response); err != nil {
		span.SetStatus(codes.Error, err.Error())
		return err
	}
	return nil
}

func buildPortfolioPlanSelection(
	advice *models.PortfolioAdviceEnvelope,
	plan services.PortfolioPlan,
	maxParallelItems int,
) PortfolioPlanSelectionResponse {
	response := PortfolioPlanSelectionResponse{
		Mode:            "portfolio_selection",
		SelectionReason: plan.SelectionReason,
	}
	if len(plan.RootKeys) == 0 {
		response.Action = "pause"
		response.Reason = plan.PauseReason
		response.Warnings = append(response.Warnings, advice.Warnings...)
		response.Warnings = append(response.Warnings, advice.Ordering.Warnings...)
		return response
	}

	epicsByKey := make(map[string]models.PortfolioEpicEvidence, len(advice.Epics))
	for _, epic := range advice.Epics {
		epicsByKey[epic.Key] = epic
	}
	candidates := make([]PortfolioPlanCandidate, 0, len(plan.RootKeys))
	for _, key := range plan.RootKeys {
		epic, ok := epicsByKey[key]
		if !ok {
			continue
		}
		candidates = append(candidates, PortfolioPlanCandidate{
			EntityKey:     epic.Key,
			EntityType:    string(models.EntityTypeEpic),
			Title:         epic.Title,
			Status:        epic.Status,
			Priority:      epic.Priority,
			BusinessValue: epic.BusinessValue,
		})
	}
	if len(candidates) == 0 {
		response.Action = "pause"
		response.Reason = "selected_epic_evidence_unavailable"
		return response
	}
	candidates = candidates[:boundedParallelItemCount(len(candidates), maxParallelItems)]
	if len(candidates) == 1 {
		response.Action = "select_epic"
		response.Entity = &candidates[0]
		return response
	}
	response.Action = "parallel_candidates"
	response.ParallelExecution = "available"
	response.Entities = candidates
	return response
}

func portfolioPlanSelectionCandidateCount(response PortfolioPlanSelectionResponse) int {
	if response.Entity != nil {
		return 1
	}
	return len(response.Entities)
}

func outputPortfolioPlanSelectionJSON(cmd *cobra.Command, response PortfolioPlanSelectionResponse) error {
	out, err := json.MarshalIndent(response, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal portfolio plan selection: %w", err)
	}
	if _, err := fmt.Fprintln(cmd.OutOrStdout(), string(out)); err != nil {
		return fmt.Errorf("failed to write portfolio plan selection: %w", err)
	}
	return nil
}
