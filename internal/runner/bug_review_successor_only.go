package runner

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
)

type successorObligations struct {
	delta            *bugSuccessorDelta
	effectiveChanged []string
	extra            []string
	required         []string
}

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

func buildSuccessorObligations(scope bugCandidateScope, delta *bugSuccessorDelta, effective []string) successorObligations {
	extra := successorOnlyPathsFromChanged(scope.ChangedFiles, effective)
	required := scope.ChangedFiles
	if len(extra) > 0 {
		required = make([]string, 0, len(scope.ChangedFiles)+len(extra))
		required = append(required, scope.ChangedFiles...)
		required = append(required, extra...)
	}
	return successorObligations{delta: delta, effectiveChanged: effective, extra: extra, required: required}
}

type successorDeltaTarget struct {
	commit, tree string
	changed      []string
}

func successorDeltaTargets(delta *bugSuccessorDelta) []successorDeltaTarget {
	if delta == nil {
		return nil
	}
	targets := make([]successorDeltaTarget, 0, 1+len(delta.AdditionalPredecessors))
	targets = append(targets, successorDeltaTarget{commit: delta.PredecessorCommit, tree: delta.PredecessorTree, changed: delta.ChangedFiles})
	for _, extra := range delta.AdditionalPredecessors {
		targets = append(targets, successorDeltaTarget{commit: extra.PredecessorCommit, tree: extra.PredecessorTree, changed: extra.ChangedFiles})
	}
	return targets
}

func resolveSuccessorObligations(ctx context.Context, req gatepersist.Request, scope bugCandidateScope) (successorObligations, error) {
	delta, err := decodeBugSuccessorDelta(scope)
	if err != nil || delta == nil {
		return buildSuccessorObligations(scope, delta, nil), err
	}
	targets := successorDeltaTargets(delta)
	var changed []string
	for _, target := range targets {
		changed = append(changed, target.changed...)
	}
	if !hasSuccessorRepoContext(req, scope) {
		return buildSuccessorObligations(scope, delta, uniqueOrderedPaths(changed)), nil
	}
	repo, err := successorRenameRepo(ctx, req, scope)
	if err != nil {
		return buildSuccessorObligations(scope, delta, uniqueOrderedPaths(changed)), err
	}
	resolved := make([]string, 0, len(changed))
	for _, target := range targets {
		startObj, endObj := successorTargetEndpoints(scope, target)
		if startObj == "" || endObj == "" {
			return buildSuccessorObligations(scope, delta, uniqueOrderedPaths(changed)), fmt.Errorf("successor comparison identity unavailable")
		}
		renames, err := readCachedRenameSources(ctx, repo, startObj, endObj)
		if err != nil {
			return buildSuccessorObligations(scope, delta, uniqueOrderedPaths(changed)), err
		}
		resolved = append(resolved, target.changed...)
		resolved = append(resolved, renamedSourcePaths(target.changed, renames)...)
	}
	return buildSuccessorObligations(scope, delta, uniqueOrderedPaths(resolved)), nil
}

func hasSuccessorRepoContext(req gatepersist.Request, scope bugCandidateScope) bool {
	return req.EvidenceRoot != "" || req.RunDir != "" || (scope.Source != nil && scope.Source.SourceRoot != "") || scope.ProjectRoot != ""
}

func successorTargetEndpoints(scope bugCandidateScope, target successorDeltaTarget) (string, string) {
	startObj := target.tree
	if !validGitHash(startObj) {
		startObj = target.commit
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

func successorRenameRepo(ctx context.Context, req gatepersist.Request, scope bugCandidateScope) (string, error) {
	candidates := successorRepoCandidates(req, scope)
	var lastErr error
	for _, dir := range candidates {
		repo, err := resolveCachedRenameRepo(ctx, dir)
		if err == nil {
			return repo, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		return "", fmt.Errorf("successor rename repository unavailable")
	}
	return "", fmt.Errorf("successor rename repository unavailable: %w", lastErr)
}

func successorRepoCandidates(req gatepersist.Request, scope bugCandidateScope) []string {
	var candidates []string
	if req.EvidenceRoot != "" || req.RunDir != "" {
		candidates = append(candidates, bugEvidenceProject(req))
	}
	if scope.Source != nil && scope.Source.SourceRoot != "" {
		candidates = append(candidates, scope.Source.SourceRoot)
	}
	if scope.ProjectRoot != "" {
		candidates = append(candidates, scope.ProjectRoot)
	}
	return candidates
}

func resolveCachedRenameRepo(ctx context.Context, dir string) (string, error) {
	cache := evalTreeCache(ctx)
	if cache != nil {
		cache.mu.Lock()
		repo, ok := cache.repos[dir]
		err, errOk := cache.repoErrs[dir]
		cache.mu.Unlock()
		if ok || errOk {
			return repo, err
		}
	}
	repo, _, err := candidateRepository(ctx, dir)
	if cache != nil {
		cache.mu.Lock()
		if cache.repos == nil {
			cache.repos = map[string]string{}
			cache.repoErrs = map[string]error{}
		}
		if _, exists := cache.repos[dir]; !exists {
			cache.repoLookups++
			cache.repos[dir] = repo
			cache.repoErrs[dir] = err
		}
		cache.mu.Unlock()
	}
	return repo, err
}

func readCachedRenameSources(ctx context.Context, repo, startObj, endObj string) (map[string]string, error) {
	key := repo + "\x00" + startObj + "\x00" + endObj
	if cached, err, hit := lookupCachedRenames(ctx, key); hit {
		return cached, err
	}
	renames, err := fetchRenameSources(ctx, repo, startObj, endObj)
	storeCachedRenames(ctx, key, renames, err)
	return renames, err
}

func lookupCachedRenames(ctx context.Context, key string) (map[string]string, error, bool) {
	cache := evalTreeCache(ctx)
	if cache == nil {
		return nil, nil, false
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cached, ok := cache.renames[key]
	err, errOk := cache.renameErrs[key]
	return cached, err, ok || errOk
}

func storeCachedRenames(ctx context.Context, key string, renames map[string]string, err error) {
	cache := evalTreeCache(ctx)
	if cache == nil {
		return
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.renames == nil {
		cache.renames = map[string]map[string]string{}
		cache.renameErrs = map[string]error{}
	}
	if _, exists := cache.renames[key]; !exists {
		if _, errExists := cache.renameErrs[key]; !errExists {
			cache.renameReads++
			cache.renames[key] = renames
			cache.renameErrs[key] = err
		}
	}
}

func fetchRenameSources(ctx context.Context, repo, startObj, endObj string) (map[string]string, error) {
	data, err := gitutil.Command(ctx, "-c", "core.fsmonitor=false", "-C", repo, "diff", "--no-ext-diff", "--name-status", "-z", "--find-renames", startObj, endObj).Output()
	if err != nil {
		return nil, fmt.Errorf("read frozen rename context: %w", err)
	}
	return parseGitRenameStatus(data, false)
}

func parseGitRenameStatus(data []byte, requireUTF8 bool) (map[string]string, error) {
	parts := strings.Split(string(data), "\x00")
	if len(data) > 0 && parts[len(parts)-1] != "" {
		return nil, fmt.Errorf("invalid frozen rename status")
	}
	result := make(map[string]string)
	for i := 0; i < len(parts)-1; {
		next, err := parseGitRenameRecord(parts, i, requireUTF8, result)
		if err != nil {
			return nil, err
		}
		i = next
	}
	return result, nil
}

func parseGitRenameRecord(parts []string, i int, requireUTF8 bool, result map[string]string) (int, error) {
	status := parts[i]
	if i+1 >= len(parts)-1 {
		return 0, fmt.Errorf("invalid frozen rename status")
	}
	first := parts[i+1]
	if !strings.HasPrefix(status, "R") && !strings.HasPrefix(status, "C") {
		return i + 2, nil
	}
	if i+2 >= len(parts)-1 {
		return 0, fmt.Errorf("invalid frozen rename status")
	}
	dest := parts[i+2]
	if requireUTF8 && (!utf8.ValidString(first) || !utf8.ValidString(dest)) {
		return 0, fmt.Errorf("rename source is not valid UTF-8")
	}
	if strings.HasPrefix(status, "R") {
		result[dest] = first
	}
	return i + 3, nil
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
	ob, err := resolveSuccessorObligations(ctx, req, scope)
	if err != nil {
		return err
	}
	if len(ob.extra) == 0 {
		return nil
	}
	var angles map[string]bugAngle
	if err := decodeReviewAngles(angleData, &angles); err != nil {
		return fmt.Errorf("validated coverage receipt angles are invalid: %w", err)
	}
	return missingSuccessorOnlyAngleGap(angles, ob.extra)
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
