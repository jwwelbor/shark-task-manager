package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
)

func resolvePredecessorFindingPaths(ctx context.Context, req gatepersist.Request, decisions []bugReviewDecision) error {
	_, scopeData, err := readBugEvidence(req, "bug_review_scope")
	if err != nil {
		return fmt.Errorf("finding scope unavailable: %w: %w", errReviewUnknownScope, err)
	}
	var scope bugCandidateScope
	if err := decodeReviewJSON(scopeData, &scope); err != nil {
		return fmt.Errorf("finding scope invalid: %w: %w", errReviewUnknownScope, err)
	}
	angles, err := readOptionalPredecessorAngles(req)
	if err != nil {
		return err
	}
	return resolveV3PacketFindingPaths(ctx, req, scope, decisions, angles)
}

func readOptionalPredecessorAngles(req gatepersist.Request) (map[string]bugAngle, error) {
	envelope, err := workercontrol.Decode(req.EnvelopeJSON)
	if err != nil {
		return nil, fmt.Errorf("finding envelope invalid: %w: %w", errReviewUnknownScope, err)
	}
	if !hasBugEvidence(envelope.Evidence, "bug_review_angles") {
		return nil, nil
	}
	_, angleData, err := readBugEvidence(req, "bug_review_angles")
	if err != nil {
		return nil, fmt.Errorf("finding angle evidence unavailable: %w: %w", errReviewUnknownScope, err)
	}
	var angles map[string]bugAngle
	if err := decodeReviewAngles(angleData, &angles); err != nil {
		return nil, fmt.Errorf("finding angle evidence invalid: %w: %w", errReviewUnknownScope, err)
	}
	return angles, nil
}

func resolveV3PacketFindingPaths(ctx context.Context, req gatepersist.Request, scope bugCandidateScope, decisions []bugReviewDecision, angles map[string]bugAngle) error {
	paths, err := collectV3FindingResolutionPaths(decisions, angles)
	if err != nil || len(paths) == 0 {
		return err
	}
	trees, err := boundFindingScopeTrees(req, scope)
	if err != nil {
		return err
	}
	return resolvePathsAgainstTrees(ctx, req, trees, paths)
}

func collectV3FindingResolutionPaths(decisions []bugReviewDecision, angles map[string]bugAngle) ([]string, error) {
	seen := make(map[string]bool)
	for _, d := range decisions {
		if err := addFindingResolutionScope(seen, string(d.File), d.RelatedFiles); err != nil {
			return nil, err
		}
	}
	for _, angle := range angles {
		if angle.ReviewContractVersion != 3 {
			continue
		}
		for _, f := range angle.Findings {
			if err := addFindingResolutionScope(seen, string(f.File), f.RelatedFiles); err != nil {
				return nil, err
			}
		}
	}
	paths := make([]string, 0, len(seen))
	for p := range seen {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths, nil
}

func addFindingResolutionScope(seen map[string]bool, primary string, rawRelated json.RawMessage) error {
	if !validReviewGitPath(primary) {
		return fmt.Errorf("invalid finding primary path: %w", errReviewUnknownScope)
	}
	related, err := findingRelatedPaths(rawRelated)
	if err != nil {
		return fmt.Errorf("%w: %w", err, errReviewUnknownScope)
	}
	seen[primary] = true
	for _, path := range related {
		seen[path] = true
	}
	return nil
}

func boundFindingScopeTrees(req gatepersist.Request, scope bugCandidateScope) ([]string, error) {
	if !validGitHash(scope.CandidateTree) || !validGitHash(scope.BaseCommit) {
		return nil, fmt.Errorf("finding scope git identity invalid: %w", errReviewUnknownScope)
	}
	var trees []string
	seen := make(map[string]bool)
	_ = appendBoundTree(&trees, seen, scope.CandidateTree)
	_ = appendBoundTree(&trees, seen, scope.BaseCommit)
	if err := addDeltaPredecessorTree(scope, seen, &trees); err != nil {
		return nil, err
	}
	if err := addReceiptPredecessorTree(req, seen, &trees); err != nil {
		return nil, err
	}
	return trees, nil
}

func appendBoundTree(trees *[]string, seen map[string]bool, oid string) error {
	if oid == "" {
		return nil
	}
	if !validGitHash(oid) {
		return fmt.Errorf("finding scope tree invalid: %w", errReviewUnknownScope)
	}
	if !seen[oid] {
		seen[oid] = true
		*trees = append(*trees, oid)
	}
	return nil
}

func addDeltaPredecessorTree(scope bugCandidateScope, seen map[string]bool, trees *[]string) error {
	if len(scope.SuccessorDelta) == 0 {
		return nil
	}
	delta, err := decodeBugSuccessorDelta(scope)
	if err != nil || delta == nil {
		return fmt.Errorf("finding scope successor delta invalid: %w", errReviewUnknownScope)
	}
	for _, target := range successorDeltaTargets(delta) {
		oid := target.tree
		if oid == "" {
			oid = target.commit
		}
		if err := appendBoundTree(trees, seen, oid); err != nil {
			return err
		}
	}
	return nil
}

func preferredTreeOID(tree, commit string) string {
	if tree != "" {
		return tree
	}
	return commit
}

func addReceiptPredecessorTree(req gatepersist.Request, seen map[string]bool, trees *[]string) error {
	if req.RunDir == "" {
		return nil
	}
	receipt, exists, err := gaterun.ReadCaptureReceipt(req.RunDir)
	if err != nil {
		return fmt.Errorf("finding scope capture receipt invalid: %w: %w", errReviewUnknownScope, err)
	}
	if !exists {
		return nil
	}
	if err := appendBoundTree(trees, seen, preferredTreeOID(receipt.PredecessorTree, receipt.PredecessorCommit)); err != nil {
		return err
	}
	if err := appendBoundTree(trees, seen, preferredTreeOID(receipt.ComparisonTree, receipt.ComparisonCommit)); err != nil {
		return err
	}
	for _, ref := range receipt.AdditionalComparisons {
		if err := appendBoundTree(trees, seen, preferredTreeOID(ref.Tree, ref.Commit)); err != nil {
			return err
		}
	}
	return nil
}

func resolvePathsAgainstTrees(ctx context.Context, req gatepersist.Request, trees, unresolved []string) error {
	for _, tree := range trees {
		if len(unresolved) == 0 {
			return nil
		}
		entries, err := readCachedReviewTree(ctx, req, tree)
		if err != nil {
			return fmt.Errorf("read bound finding tree %s: %w: %w", tree, errReviewUnknownScope, err)
		}
		unresolved = filterUnresolvedPaths(unresolved, entries)
	}
	if len(unresolved) > 0 {
		return fmt.Errorf("review finding path %s is unresolvable in bound scope: %w", quoteReviewGitPath(unresolved[0]), errReviewUnknownScope)
	}
	return nil
}

func readCachedReviewTree(ctx context.Context, req gatepersist.Request, tree string) (map[string]string, error) {
	cache := evalTreeCache(ctx)
	if cache != nil {
		cache.mu.Lock()
		entries, ok := cache.trees[tree]
		cachedErr := cache.errs[tree]
		cache.mu.Unlock()
		if ok {
			return entries, cachedErr
		}
	}
	observeReviewWork(ctx, reviewWorkEvent{kind: "tree-read", run: evalRunID(ctx, req.RunID), phase: req.Gate, tree: tree})
	entries, err := loadReviewTreeEntries(ctx, req, tree)
	if cache != nil {
		cache.mu.Lock()
		cache.trees[tree] = entries
		cache.errs[tree] = err
		cache.mu.Unlock()
	}
	return entries, err
}

func loadReviewTreeEntries(ctx context.Context, req gatepersist.Request, tree string) (map[string]string, error) {
	entries := map[string]string{}
	if !validGitHash(tree) {
		return entries, fmt.Errorf("invalid tree identity")
	}
	repo, _, err := candidateRepository(ctx, bugEvidenceProject(req))
	if err != nil {
		return entries, fmt.Errorf("read tree entries: %w", err)
	}
	out, err := gitutil.Command(ctx, "-c", "core.fsmonitor=false", "-C", repo, "ls-tree", "-rtz", "--full-tree", tree).Output()
	if err != nil {
		return entries, fmt.Errorf("read tree entries: %w", err)
	}
	if err := indexReviewTree(entries, out); err != nil {
		return entries, fmt.Errorf("read tree entries: %w", err)
	}
	return entries, nil
}

func filterUnresolvedPaths(unresolved []string, entries map[string]string) []string {
	var next []string
	for _, path := range unresolved {
		if meta, ok := entries[path]; !ok || strings.HasPrefix(meta, "040000 ") {
			next = append(next, path)
		}
	}
	return next
}
