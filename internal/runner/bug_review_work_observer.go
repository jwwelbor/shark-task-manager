package runner

import (
	"context"
	"log/slog"
	"os"
	"sync"

	"github.com/google/uuid"
)

// reviewWorkObserver is request-scoped diagnostic instrumentation; callers that
// do not install one incur no persistent metrics or cross-request state.
type reviewWorkObserver struct {
	events []reviewWorkEvent
}

type reviewWorkEvent struct {
	kind, run, phase, operation, tree string
	cutoff                            int64
}

type reviewWorkObserverKey struct{}
type reviewWorkPhaseKey struct{}
type reviewWorkEvaluationKey struct{}
type reviewEvalTreesKey struct{}
type reviewEvalRunKey struct{}

type reviewEvalTreeCache struct {
	mu          sync.Mutex
	trees       map[string]map[string]string
	errs        map[string]error
	renames     map[string]map[string]string
	renameErrs  map[string]error
	repos       map[string]string
	repoErrs    map[string]error
	repoLookups int
	renameReads int
}

func newReviewEvaluation(ctx context.Context) context.Context {
	ctx = context.WithValue(ctx, reviewWorkEvaluationKey{}, uuid.NewString())
	return context.WithValue(ctx, reviewEvalTreesKey{}, &reviewEvalTreeCache{
		trees:      map[string]map[string]string{},
		errs:       map[string]error{},
		renames:    map[string]map[string]string{},
		renameErrs: map[string]error{},
		repos:      map[string]string{},
		repoErrs:   map[string]error{},
	})
}

func withReviewEvaluationRun(ctx context.Context, runID string) context.Context {
	if runID == "" {
		return ctx
	}
	return context.WithValue(ctx, reviewEvalRunKey{}, runID)
}

func evalRunID(ctx context.Context, fallback string) string {
	if runID, ok := ctx.Value(reviewEvalRunKey{}).(string); ok && runID != "" {
		return runID
	}
	return fallback
}

func evalTreeCache(ctx context.Context) *reviewEvalTreeCache {
	cache, _ := ctx.Value(reviewEvalTreesKey{}).(*reviewEvalTreeCache)
	return cache
}

func reviewWork(ctx context.Context) *reviewWorkObserver {
	observer, _ := ctx.Value(reviewWorkObserverKey{}).(*reviewWorkObserver)
	return observer
}

func observeReviewWork(ctx context.Context, event reviewWorkEvent) {
	if phase, ok := ctx.Value(reviewWorkPhaseKey{}).(string); ok {
		event.phase = phase
	}
	id, _ := ctx.Value(reviewWorkEvaluationKey{}).(string)
	slog.DebugContext(ctx, "review.comparison.work", "kind", event.kind, "run_id", event.run, "phase", event.phase, "cutoff", event.cutoff, "operation", event.operation, "tree", event.tree, "evaluation_id", id, "process_id", os.Getpid())
	if observer := reviewWork(ctx); observer != nil {
		observer.events = append(observer.events, event)
	}
}
