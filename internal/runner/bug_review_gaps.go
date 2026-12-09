package runner

import (
	"errors"
	"fmt"
	"sort"
)

type reviewCoverageGap struct {
	path  string
	cause error
}

func (g reviewCoverageGap) Error() string    { return g.cause.Error() }
func (g reviewCoverageGap) Unwrap() error    { return g.cause }
func reviewGap(path string, err error) error { return reviewCoverageGap{path: path, cause: err} }

func appendAngleIssues(issues []error, angle string, err error) []error {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, item := range joined.Unwrap() {
			issues = appendAngleIssues(issues, angle, item)
		}
		return issues
	}
	return append(issues, fmt.Errorf("angle %s: %w", angle, err))
}

func orderedReviewIssues(issues []error, manifest []string) error {
	ranks := make(map[string]int, len(manifest))
	for i, path := range manifest {
		ranks[path] = i
	}
	rank := func(err error) int {
		var gap reviewCoverageGap
		if errors.As(err, &gap) {
			if i, ok := ranks[gap.path]; ok {
				return i
			}
		}
		return len(manifest)
	}
	sort.SliceStable(issues, func(i, j int) bool { return rank(issues[i]) < rank(issues[j]) })
	return errors.Join(issues...)
}
