package runner

import (
	"context"
	"log/slog"
	"os"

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

func newReviewEvaluation(ctx context.Context) context.Context {
	return context.WithValue(ctx, reviewWorkEvaluationKey{}, uuid.NewString())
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
