package runner

import (
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/stretchr/testify/require"
)

// The operator must see why carry reopened, not a generic missing predecessor,
// and internal evidence errors must not reach the preview.
func TestTC002PreviewKeepsBoundedReopenReason(t *testing.T) {
	seed := &reviewPredecessorSeed{Baseline: "base", PlanDigest: "plan"}
	secret := errors.New("open /private/evidence: denied")
	barrier := func(causes ...error) *activeReviewFindings {
		state := newActiveReviewFindings()
		for _, cause := range causes {
			state.updateUnknownBoundary(activeReviewEvent{unknown: true, unknownCause: cause})
		}
		return state
	}
	cases := []struct {
		name   string
		state  *activeReviewFindings
		reason string
	}{
		{"unscoped finding", barrier(errReviewUnknownScope), "unknown finding scope in review history"},
		{"unverified evidence", barrier(reviewBarrierCause(secret)), "invalid predecessor: review evidence could not be verified"},
		{"first cause stands", barrier(errReviewUnknownScope, reviewBarrierCause(secret), nil), "unknown finding scope in review history"},
		{"baseline", &activeReviewFindings{latest: &reviewPredecessorSeed{Baseline: "other"}}, "predecessor scope differs"},
		{"no predecessor", newActiveReviewFindings(), "validated predecessor unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			credit := &bugCredit{activeHistoryLoaded: true, activeHistory: tc.state}
			got, err := credit.latestReviewSeed(context.Background(), gatepersist.Request{}, seed.Baseline, seed.PlanDigest)
			require.Nil(t, got)
			require.Equal(t, tc.reason, previewUnavailableReason(err))
		})
	}
}
