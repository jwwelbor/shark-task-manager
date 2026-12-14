package runner

import (
	"context"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
)

// successorOnlyPathsFromChanged returns ordered, unique paths present in changed
// that are absent from manifest. Restored, predecessor-only deleted, and
// predecessor-only renamed-away paths sit here and require direct fresh review.
func successorOnlyPathsFromChanged(manifest, changed []string) []string {
	if len(changed) == 0 {
		return []string{}
	}
	inManifest := pathSet(manifest)
	seen := make(map[string]bool)
	extra := []string{}
	for _, path := range changed {
		if inManifest[path] || seen[path] {
			continue
		}
		seen[path] = true
		extra = append(extra, path)
	}
	return extra
}

func successorOnlyPathsForScope(ctx context.Context, req gatepersist.Request, scope bugCandidateScope, delta *bugSuccessorDelta) []string {
	return successorOnlyPathsFromChanged(scope.ChangedFiles, successorChangedPaths(ctx, req, scope, delta))
}

func successorChangedPaths(ctx context.Context, req gatepersist.Request, scope bugCandidateScope, delta *bugSuccessorDelta) []string {
	if delta == nil {
		return nil
	}
	changed := make([]string, len(delta.ChangedFiles))
	copy(changed, delta.ChangedFiles)
	startObj, endObj := successorGitEndpoints(scope, delta)
	if startObj == "" || endObj == "" {
		return changed
	}
	repo := successorRenameRepo(ctx, req, scope)
	if repo == "" {
		return changed
	}
	renames := readCachedRenameSources(ctx, repo, startObj, endObj)
	return append(changed, renamedSourcePaths(changed, renames)...)
}

func successorGitEndpoints(scope bugCandidateScope, delta *bugSuccessorDelta) (string, string) {
	startObj := delta.PredecessorTree
	if !validGitHash(startObj) {
		startObj = delta.PredecessorCommit
	}
	endObj := scope.CandidateTree
	if !validGitHash(endObj) {
		endObj = scope.CandidateCommit
	}
	if !validGitHash(startObj) || !validGitHash(endObj) {
		return "", ""
	}
	return startObj, endObj
}

func successorRenameRepo(ctx context.Context, req gatepersist.Request, scope bugCandidateScope) string {
	candidates := []string{}
	if req.EvidenceRoot != "" || req.RunDir != "" {
		candidates = append(candidates, bugEvidenceProject(req))
	}
	if scope.Source != nil && scope.Source.SourceRoot != "" {
		candidates = append(candidates, scope.Source.SourceRoot)
	}
	if scope.ProjectRoot != "" {
		candidates = append(candidates, scope.ProjectRoot)
	}
	for _, dir := range candidates {
		if repo, _, err := candidateRepository(ctx, dir); err == nil {
			return repo
		}
	}
	return ""
}

func readCachedRenameSources(ctx context.Context, repo, startObj, endObj string) map[string]string {
	key := repo + "\x00" + startObj + "\x00" + endObj
	cache := evalTreeCache(ctx)
	if cache != nil {
		cache.mu.Lock()
		cached, ok := cache.renames[key]
		cache.mu.Unlock()
		if ok {
			return cached
		}
	}
	data, err := gitutil.Command(ctx, "-c", "core.fsmonitor=false", "-C", repo, "diff", "--no-ext-diff", "--name-status", "-z", "--find-renames", startObj, endObj).Output()
	if err != nil {
		return nil
	}
	renames := parseRenameStatusOutput(data)
	if cache != nil {
		cache.mu.Lock()
		if cache.renames == nil {
			cache.renames = map[string]map[string]string{}
		}
		cache.renames[key] = renames
		cache.mu.Unlock()
	}
	return renames
}

func parseRenameStatusOutput(data []byte) map[string]string {
	parts := strings.Split(string(data), "\x00")
	result := make(map[string]string)
	for i := 0; i < len(parts)-1; {
		status := parts[i]
		i++
		if i >= len(parts)-1 {
			break
		}
		first := parts[i]
		i++
		if !strings.HasPrefix(status, "R") && !strings.HasPrefix(status, "C") {
			continue
		}
		if i >= len(parts)-1 {
			break
		}
		dest := parts[i]
		i++
		if strings.HasPrefix(status, "R") {
			result[dest] = first
		}
	}
	return result
}

func requiredReviewPathsForScope(ctx context.Context, req gatepersist.Request, scope bugCandidateScope) ([]string, *bugSuccessorDelta, error) {
	delta, err := decodeBugSuccessorDelta(scope)
	extra := successorOnlyPathsForScope(ctx, req, scope, delta)
	if len(extra) == 0 {
		return scope.ChangedFiles, delta, err
	}
	required := make([]string, 0, len(scope.ChangedFiles)+len(extra))
	required = append(required, scope.ChangedFiles...)
	required = append(required, extra...)
	return required, delta, err
}

func verifyReceiptSuccessorOnlyCoverage(req gatepersist.Request, scope bugCandidateScope) error {
	_, angleData, err := readBugEvidence(req, "bug_review_angles")
	if err != nil {
		return err
	}
	return verifyReceiptSuccessorOnlyCoverageBytes(context.Background(), req, scope, angleData)
}

func verifyReceiptSuccessorOnlyCoverageBytes(ctx context.Context, req gatepersist.Request, scope bugCandidateScope, angleData []byte) error {
	if len(scope.SuccessorDelta) == 0 {
		return nil
	}
	delta, err := decodeBugSuccessorDelta(scope)
	if err != nil {
		return err
	}
	extra := successorOnlyPathsForScope(ctx, req, scope, delta)
	if len(extra) == 0 {
		return nil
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
