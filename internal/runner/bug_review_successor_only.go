package runner

import (
	"fmt"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
)

// successorOnlyPaths returns ordered, unique paths present in delta.ChangedFiles
// that are absent from manifest. Restored, predecessor-only deleted, and
// predecessor-only renamed-away paths sit here and require direct fresh review.
func successorOnlyPaths(manifest []string, delta *bugSuccessorDelta) []string {
	if delta == nil || len(delta.ChangedFiles) == 0 {
		return []string{}
	}
	inManifest := pathSet(manifest)
	seen := make(map[string]bool)
	extra := []string{}
	for _, path := range delta.ChangedFiles {
		if inManifest[path] || seen[path] {
			continue
		}
		seen[path] = true
		extra = append(extra, path)
	}
	return extra
}

func requiredReviewPaths(scope bugCandidateScope) ([]string, *bugSuccessorDelta, error) {
	delta, err := decodeBugSuccessorDelta(scope)
	extra := successorOnlyPaths(scope.ChangedFiles, delta)
	if len(extra) == 0 {
		return scope.ChangedFiles, delta, err
	}
	required := make([]string, 0, len(scope.ChangedFiles)+len(extra))
	required = append(required, scope.ChangedFiles...)
	required = append(required, extra...)
	return required, delta, err
}

func verifyReceiptSuccessorOnlyCoverage(req gatepersist.Request, scope bugCandidateScope) error {
	if len(scope.SuccessorDelta) == 0 {
		return nil
	}
	delta, err := decodeBugSuccessorDelta(scope)
	if err != nil {
		return err
	}
	extra := successorOnlyPaths(scope.ChangedFiles, delta)
	if len(extra) == 0 {
		return nil
	}
	_, angleData, err := readBugEvidence(req, "bug_review_angles")
	if err != nil {
		return err
	}
	var angles map[string]bugAngle
	if err := decodeReviewAngles(angleData, &angles); err != nil {
		return fmt.Errorf("validated coverage receipt angles are invalid: %w", err)
	}
	return missingSuccessorOnlyAngleGap(angles, extra)
}

func missingSuccessorOnlyAngleGap(angles map[string]bugAngle, extra []string) error {
	for _, name := range reviewAngleNames {
		angle, found := angles[name]
		if !found {
			return fmt.Errorf("validated coverage receipt missing angle %s", name)
		}
		seen := pathSet(angle.ReviewedFiles)
		for _, path := range extra {
			if !seen[path] {
				return fmt.Errorf("angle %s: coverage incomplete: missing %s", name, quoteReviewGitPath(path))
			}
		}
	}
	return nil
}
