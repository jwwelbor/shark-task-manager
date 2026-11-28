package commands

import (
	"cmp"
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// b091Spans records the spans ended during one test.
func b091Spans(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	original := otel.GetTracerProvider()
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	otel.SetTracerProvider(provider)
	t.Cleanup(func() {
		assert.NoError(t, provider.Shutdown(context.Background()))
		otel.SetTracerProvider(original)
	})
	return recorder
}

// b091AdvanceFailure is one way a `status advance` fails. arrange changes the
// default fakes; a nil arrange changes nothing.
type b091AdvanceFailure struct {
	key, current, outcome, description string
	workdir                            string
	arrange                            func(t *testing.T, svc *b091Service)
}

var b091AdvanceFailures = map[string]b091AdvanceFailure{
	"bad_key":         {key: "zzz"},
	"status_read":     {description: "boom", arrange: b091FailRead},
	"resolver":        {current: "parked", description: "unresolved", arrange: b091FailResolver},
	"unknown_outcome": {outcome: "nope", description: "unknown outcome"},
	"question_block":  {arrange: b091FailQuestion},
	"transition":      {description: "failed to transition status: boom", arrange: b091FailTransition},
	"workdir":         {workdir: "/x", description: "--workdir is only supported when advancing bug research"},
}

func b091FailRead(_ *testing.T, svc *b091Service) { svc.infoErr = errors.New("boom") }

func b091FailTransition(_ *testing.T, svc *b091Service) { svc.transErr = errors.New("boom") }

func b091FailResolver(t *testing.T, _ *b091Service) {
	b091Parked(t, &b091Resolver{err: errors.New("unresolved")})
}

// b091FailQuestion blocks the entity; b091Advance restores the dependency.
func b091FailQuestion(*testing.T, *b091Service) {
	advanceQuestionBlocker = func() questionBlockChecker {
		return questionBlockerFunc(func(context.Context, models.EntityType, string) (*services.QuestionBlock, error) {
			return &services.QuestionBlock{QuestionKey: "Q001"}, nil
		})
	}
}

// A6: each failure in b091AdvanceFailures, a parked entity with unusable
// history included, ends its shark.advance span as an error.
func TestB091Advance_A6_FailureMarksSpanError(t *testing.T) {
	for name, tc := range b091AdvanceFailures {
		t.Run(name, func(t *testing.T) {
			b091Parked(t, &b091Resolver{target: "bravo"})
			svc := &b091Service{info: b091Info(b091TaskKey, cmp.Or(tc.current, "alpha"), "bravo")}
			b091Advance(t, svc)
			if tc.arrange != nil {
				tc.arrange(t, svc)
			}
			spans := b091Spans(t)
			flags := map[string]string{"outcome": tc.outcome}
			if tc.workdir != "" {
				flags["workdir"] = tc.workdir
			}
			cmd := b091Command(t, addStatusAdvanceFlags, flags)
			key := cmp.Or(tc.key, b091TaskKey)
			_, err := b091Output(t, false, func() error { return runStatusAdvance(cmd, []string{key}) })
			require.Error(t, err)
			ended := spans.Ended()
			require.Len(t, ended, 1)
			assert.Equal(t, "shark.advance", ended[0].Name())
			assert.Equal(t, codes.Error, ended[0].Status().Code)
			if tc.description != "" {
				assert.Equal(t, tc.description, ended[0].Status().Description)
			}
		})
	}
}

// The error status is specific to failures: a resumed advance leaves it unset.
func TestB091Advance_A6_SuccessLeavesSpanStatusUnset(t *testing.T) {
	b091Parked(t, &b091Resolver{target: "bravo"})
	b091Advance(t, &b091Service{info: b091Info(b091TaskKey, "parked", "bravo")})
	spans := b091Spans(t)
	_, err := b091RunAdvance(t, nil)
	require.NoError(t, err)
	require.Len(t, spans.Ended(), 1)
	assert.Equal(t, codes.Unset, spans.Ended()[0].Status().Code)
}
