package gaterun

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func completeTC001Coverage() ReviewCoverage {
	return ReviewCoverage{
		Version: 1, EntityKey: "B001", EntityType: "bug", Gate: "code_review", Outcome: "fail", SourceStatus: "code_review",
		RunID: "review-1", OperationDigest: strings.Repeat("a", 64), Baseline: strings.Repeat("b", 40), PlanDigest: strings.Repeat("c", 64),
		CandidateCommit: strings.Repeat("d", 40), CandidateTree: strings.Repeat("e", 40), DiffDigest: strings.Repeat("f", 64),
		ScopeDigest: strings.Repeat("1", 64), AnglesDigest: strings.Repeat("2", 64), DecisionsDigest: strings.Repeat("3", 64),
	}
}

func TestTC001ReviewCoverageCreatesOnceAndRejectsRebinding(t *testing.T) {
	dir := newRunDir(t)
	want := completeTC001Coverage()
	created, err := CreateReviewCoverage(dir, want)
	require.NoError(t, err)
	require.True(t, created)
	created, err = CreateReviewCoverage(dir, want)
	require.NoError(t, err)
	require.False(t, created)
	got, exists, err := ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, want, *got)
	other := want
	other.OperationDigest = strings.Repeat("9", 64)
	_, err = CreateReviewCoverage(dir, other)
	require.Error(t, err)
	got, exists, err = ReadReviewCoverage(dir)
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, want, *got)
}

func TestTC001ReviewCoverageRejectsIncompleteIdentity(t *testing.T) {
	for name, edit := range map[string]func(*ReviewCoverage){
		"version":   func(c *ReviewCoverage) { c.Version = 0 },
		"entity":    func(c *ReviewCoverage) { c.EntityKey = "" },
		"run":       func(c *ReviewCoverage) { c.RunID = "" },
		"operation": func(c *ReviewCoverage) { c.OperationDigest = "" },
		"scope":     func(c *ReviewCoverage) { c.ScopeDigest = "" },
		"angles":    func(c *ReviewCoverage) { c.AnglesDigest = "" },
		"decisions": func(c *ReviewCoverage) { c.DecisionsDigest = "" },
	} {
		t.Run(name, func(t *testing.T) {
			dir := newRunDir(t)
			c := completeTC001Coverage()
			edit(&c)
			_, err := CreateReviewCoverage(dir, c)
			require.Error(t, err)
			_, exists, err := ReadReviewCoverage(dir)
			require.NoError(t, err)
			require.False(t, exists)
		})
	}
}
