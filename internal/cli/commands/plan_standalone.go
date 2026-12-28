// `shark plan bugs|change-cards|tech-debt`: standalone tier selection.

package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// ParallelPlanResponse is the distinct JSON envelope returned when two or
// more workflow-ready standalone entities are available in the same tier.
type ParallelPlanResponse struct {
	Action            string         `json:"action"`
	RootKey           string         `json:"root_key"`
	RootType          string         `json:"root_type"`
	ParallelExecution string         `json:"parallel_execution"`
	Entities          []NextResponse `json:"entities"`
	Prompt            string         `json:"prompt"`
}

func runStandalonePlan(
	ctx context.Context,
	span trace.Span,
	collection services.StandalonePlanCollection,
	maxParallelItems int,
) error {
	plan, err := planGetStandalonePlanner().Plan(ctx, collection)
	if err != nil {
		return handlePlanResolutionError(span, "collection", string(collection), err)
	}
	if len(plan.Layers) == 0 {
		return outputPlanResult(span, standalonePlanNoWorkResponse(collection))
	}
	cache, err := newPlanAdapterCache(ctx, maxParallelItems)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		return err
	}

	for _, layer := range plan.Layers {
		entities, err := resolvePlanStandaloneLayer(ctx, cache.nextAdapterCache, layer, maxParallelItems)
		if err != nil {
			return handlePlanResolutionError(span, "collection", string(collection), err)
		}
		switch len(entities) {
		case 0:
			continue
		case 1:
			return outputPlanResult(span, entities[0])
		default:
			batch := newParallelPlanResponse(string(collection), "collection", entities)
			prepared := preparePlanParallelForOutput(*batch)
			span.SetAttributes(
				attribute.String("mode", "collection_dispatch"),
				attribute.String("action", prepared.Action),
				attribute.Int("parallel.entity_count", len(prepared.Entities)),
			)
			return outputParallelPlanJSON(prepared)
		}
	}

	return outputPlanResult(span, standalonePlanNoWorkResponse(collection))
}

func standalonePlanNoWorkResponse(collection services.StandalonePlanCollection) NextResponse {
	return NextResponse{
		EntityKey:  string(collection),
		EntityType: standaloneCollectionEntityType(collection),
		Status:     "no_dispatchable_work",
		Action:     "pause",
	}
}

// resolvePlanStandaloneLayer keeps keyed next's resolution mode, so Question
// holds and the rework stop still apply, while automatic hops stay virtual
// (B136).
func resolvePlanStandaloneLayer(
	ctx context.Context,
	cache *nextAdapterCache,
	layer []services.StandalonePlanCandidate,
	maxParallelItems int,
) ([]NextResponse, error) {
	installPlanOverlay(cache)
	limit := boundedParallelItemCount(len(layer), maxParallelItems)
	entities := make([]NextResponse, 0, limit)
	for _, candidate := range layer {
		resp, err := resolveNext(ctx, cache, string(candidate.EntityType), candidate.Key, 0)
		if err != nil {
			return nil, fmt.Errorf("resolve %s %s: %w", candidate.EntityType, candidate.Key, err)
		}
		if resp.Action == "error" {
			return nil, fmt.Errorf("resolve %s %s: %s", candidate.EntityType, candidate.Key, resp.Error)
		}
		if resp.Action == "spawn_agent" {
			entities = append(entities, resp)
			if len(entities) == limit {
				break
			}
		}
	}
	return entities, nil
}

func preparePlanParallelForOutput(batch ParallelPlanResponse) ParallelPlanResponse {
	for i := range batch.Entities {
		batch.Entities[i] = preparePlanNextResponseForOutput(batch.Entities[i])
	}
	return batch
}

func parseStandaloneCollection(value string) (services.StandalonePlanCollection, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "bugs":
		return services.StandalonePlanBugs, true
	case "change-cards", "changes":
		return services.StandalonePlanChangeCards, true
	case "tech-debt", "tech-debts":
		return services.StandalonePlanTechDebt, true
	default:
		return "", false
	}
}

func standaloneCollectionEntityType(collection services.StandalonePlanCollection) string {
	switch collection {
	case services.StandalonePlanBugs:
		return string(models.EntityTypeBug)
	case services.StandalonePlanChangeCards:
		return string(models.EntityTypeChange)
	case services.StandalonePlanTechDebt:
		return string(models.EntityTypeTechDebt)
	default:
		return "unknown"
	}
}

func newParallelPlanResponse(rootKey, rootType string, entities []NextResponse) *ParallelPlanResponse {
	return &ParallelPlanResponse{
		Action:            "parallel_dispatch",
		RootKey:           rootKey,
		RootType:          rootType,
		ParallelExecution: "available",
		Entities:          entities,
		Prompt:            parallelPlanPrompt,
	}
}

func outputParallelPlanJSON(resp ParallelPlanResponse) error {
	out, err := json.MarshalIndent(resp, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal parallel plan response: %w", err)
	}
	fmt.Println(string(out))
	return nil
}
