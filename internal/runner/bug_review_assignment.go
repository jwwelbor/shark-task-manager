package runner

import (
	"context"
	"fmt"
	"os"
	"unicode/utf8"

	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
)

func reviewAssignmentPaths(scope bugCandidateScope, preview *ReviewPreview, angle string) ([]string, []string, error) {
	fresh, err := reviewAssignmentFreshPaths(scope, preview, angle)
	if err != nil {
		return nil, nil, err
	}
	delta, err := decodeBugSuccessorDelta(scope)
	if err != nil || delta == nil {
		return fresh, nil, err
	}
	return fresh, []string(delta.ChangedFiles), nil
}

func reviewAssignmentFreshPaths(scope bugCandidateScope, preview *ReviewPreview, angle string) ([]string, error) {
	var fresh []string
	seen := make(map[string]bool)
	for _, unit := range preview.Units {
		if unit.Angle != angle {
			continue
		}
		if seen[unit.Path] || (unit.Disposition != "fresh" && unit.Disposition != "carried") {
			return nil, fmt.Errorf("invalid angle assignment")
		}
		seen[unit.Path] = true
		if unit.Disposition == "fresh" {
			fresh = append(fresh, unit.Path)
		}
	}
	for _, path := range scope.ChangedFiles {
		if !seen[path] {
			return nil, fmt.Errorf("missing angle assignment for %q", path)
		}
	}
	if len(seen) != len(scope.ChangedFiles) {
		return nil, fmt.Errorf("angle assignment differs from manifest")
	}
	return fresh, nil
}

type reviewAdditionalDeltaDiff struct {
	PredecessorCommit string   `json:"predecessor_commit"`
	PredecessorTree   string   `json:"predecessor_tree,omitempty"`
	DeltaPaths        []string `json:"delta_paths"`
	DeltaContext      []string `json:"delta_context_paths"`
	DeltaDiffPath     string   `json:"delta_diff_path"`
	DeltaDiffSHA256   string   `json:"delta_diff_sha256"`
}
type reviewAngleAssignment struct {
	FreshPaths           []string                    `json:"fresh_paths"`
	DeltaPaths           []string                    `json:"delta_paths"`
	SuccessorOnlyPaths   []string                    `json:"successor_only_paths"`
	BaseContext          []string                    `json:"base_context_paths"`
	DeltaContext         []string                    `json:"delta_context_paths"`
	BaseDiffPath         string                      `json:"base_diff_path"`
	BaseDiffSHA256       string                      `json:"base_diff_sha256"`
	DeltaDiffPath        string                      `json:"delta_diff_path"`
	DeltaDiffSHA256      string                      `json:"delta_diff_sha256"`
	AdditionalDeltaDiffs []reviewAdditionalDeltaDiff `json:"additional_delta_diffs,omitempty"`
}
type reviewAssignments struct {
	RunID       string                           `json:"run_id"`
	ScopeDigest string                           `json:"scope_digest"`
	Angles      map[string]reviewAngleAssignment `json:"angles"`
}

type resolvedAssignmentTargets struct {
	baseRenames  map[string]string
	deltaRenames map[string]string
	start        string
	extraPaths   []string
	additional   []resolvedAdditionalTarget
}

type resolvedAdditionalTarget struct {
	commit  string
	tree    string
	changed []string
	context []string
}

func writeReviewAssignments(ctx context.Context, scope bugCandidateScope, preview *ReviewPreview, dir string) (*reviewAssignments, error) {
	result := &reviewAssignments{RunID: preview.RunID, ScopeDigest: preview.ScopeDigest, Angles: map[string]reviewAngleAssignment{}}
	delta, err := decodeBugSuccessorDelta(scope)
	if err != nil {
		return nil, err
	}
	targets, err := resolveAssignmentRenames(ctx, scope, delta)
	if err != nil {
		return nil, err
	}
	additionalDiffs, err := buildAdditionalDeltaDiffs(ctx, scope, dir, targets.additional)
	if err != nil {
		return nil, err
	}
	for _, angle := range reviewAngleNames {
		assignment, err := buildAngleAssignment(ctx, scope, preview, dir, angle, targets, additionalDiffs)
		if err != nil {
			return nil, err
		}
		result.Angles[angle] = assignment
	}
	return result, nil
}

func buildAngleAssignment(ctx context.Context, scope bugCandidateScope, preview *ReviewPreview, dir, angle string, targets resolvedAssignmentTargets, additional []reviewAdditionalDeltaDiff) (reviewAngleAssignment, error) {
	fresh, changed, err := reviewAssignmentPaths(scope, preview, angle)
	if err != nil {
		return reviewAngleAssignment{}, err
	}
	assignment := reviewAngleAssignment{
		FreshPaths:           append([]string{}, fresh...),
		DeltaPaths:           append([]string{}, changed...),
		SuccessorOnlyPaths:   append([]string{}, targets.extraPaths...),
		BaseContext:          renamedSourcePaths(fresh, targets.baseRenames),
		DeltaContext:         renamedSourcePaths(changed, targets.deltaRenames),
		AdditionalDeltaDiffs: cloneAdditionalDeltaDiffs(additional),
	}
	assignment.BaseDiffPath, assignment.BaseDiffSHA256, err = writeAssignmentDiff(ctx, scope, dir, scope.BaseCommit, append(fresh, assignment.BaseContext...))
	if err != nil {
		return reviewAngleAssignment{}, err
	}
	assignment.DeltaDiffPath, assignment.DeltaDiffSHA256, err = writeAssignmentDiff(ctx, scope, dir, targets.start, append(changed, assignment.DeltaContext...))
	if err != nil {
		return reviewAngleAssignment{}, err
	}
	return assignment, nil
}

func cloneAdditionalDeltaDiffs(items []reviewAdditionalDeltaDiff) []reviewAdditionalDeltaDiff {
	if len(items) == 0 {
		return nil
	}
	cloned := make([]reviewAdditionalDeltaDiff, len(items))
	for i, item := range items {
		cloned[i] = item
		cloned[i].DeltaPaths = append([]string{}, item.DeltaPaths...)
		cloned[i].DeltaContext = append([]string{}, item.DeltaContext...)
	}
	return cloned
}

func buildAdditionalDeltaDiffs(ctx context.Context, scope bugCandidateScope, dir string, targets []resolvedAdditionalTarget) ([]reviewAdditionalDeltaDiff, error) {
	if len(targets) == 0 {
		return nil, nil
	}
	diffs := make([]reviewAdditionalDeltaDiff, 0, len(targets))
	for _, target := range targets {
		paths := append(append([]string{}, target.changed...), target.context...)
		diffPath, diffSHA, err := writeAssignmentDiff(ctx, scope, dir, target.commit, paths)
		if err != nil {
			return nil, err
		}
		diffs = append(diffs, reviewAdditionalDeltaDiff{
			PredecessorCommit: target.commit,
			PredecessorTree:   target.tree,
			DeltaPaths:        append([]string{}, target.changed...),
			DeltaContext:      append([]string{}, target.context...),
			DeltaDiffPath:     diffPath,
			DeltaDiffSHA256:   diffSHA,
		})
	}
	return diffs, nil
}

func resolveAssignmentRenames(ctx context.Context, scope bugCandidateScope, delta *bugSuccessorDelta) (resolvedAssignmentTargets, error) {
	repo, err := resolveCachedRenameRepo(ctx, scope.ProjectRoot)
	if err != nil {
		return resolvedAssignmentTargets{}, fmt.Errorf("read frozen rename context: %w", err)
	}
	baseEnd := scope.CandidateCommit
	if validGitHash(scope.CandidateTree) {
		baseEnd = scope.CandidateTree
	}
	baseRenames, err := cachedUTF8RenameSources(ctx, repo, scope.BaseCommit, baseEnd)
	if err != nil {
		return resolvedAssignmentTargets{}, err
	}
	if delta == nil {
		return resolvedAssignmentTargets{baseRenames: baseRenames, deltaRenames: map[string]string{}, start: scope.CandidateCommit, extraPaths: []string{}}, nil
	}
	deltaRenames, effective, additional, err := resolveTargetRenames(ctx, repo, scope, successorDeltaTargets(delta))
	if err != nil {
		return resolvedAssignmentTargets{}, err
	}
	return resolvedAssignmentTargets{
		baseRenames:  baseRenames,
		deltaRenames: deltaRenames,
		start:        delta.PredecessorCommit,
		extraPaths:   successorOnlyPathsFromChanged(scope.ChangedFiles, effective),
		additional:   additional,
	}, nil
}

func resolveTargetRenames(ctx context.Context, repo string, scope bugCandidateScope, targets []successorDeltaTarget) (map[string]string, []string, []resolvedAdditionalTarget, error) {
	var primaryRenames map[string]string
	var effective []string
	var additional []resolvedAdditionalTarget
	for idx, target := range targets {
		startObj, endObj := successorTargetEndpoints(scope, target)
		if startObj == "" {
			startObj, endObj = target.commit, scope.CandidateCommit
		}
		renames, err := cachedUTF8RenameSources(ctx, repo, startObj, endObj)
		if err != nil {
			return nil, nil, nil, err
		}
		ctxPaths := renamedSourcePaths(target.changed, renames)
		if idx == 0 {
			primaryRenames = renames
		} else {
			additional = append(additional, resolvedAdditionalTarget{
				commit: target.commit, tree: target.tree,
				changed: append([]string{}, target.changed...), context: ctxPaths,
			})
		}
		effective = append(effective, target.changed...)
		effective = append(effective, ctxPaths...)
	}
	return primaryRenames, effective, additional, nil
}

func cachedUTF8RenameSources(ctx context.Context, repo, startObj, endObj string) (map[string]string, error) {
	renames, err := readCachedRenameSources(ctx, repo, startObj, endObj)
	if err != nil {
		return nil, err
	}
	for dest, src := range renames {
		if !utf8.ValidString(src) || !utf8.ValidString(dest) {
			return nil, fmt.Errorf("rename source is not valid UTF-8")
		}
	}
	return renames, nil
}

func renamedSourcePaths(paths []string, renames map[string]string) []string {
	selected := pathSet(paths)
	result := []string{}
	for _, path := range paths {
		if source := renames[path]; source != "" && !selected[source] {
			result = append(result, source)
			selected[source] = true
		}
	}
	return result
}

func writeAssignmentDiff(ctx context.Context, scope bugCandidateScope, dir, start string, paths []string) (string, string, error) {
	var diff []byte
	if len(paths) != 0 {
		args := []string{"--literal-pathspecs", "-C", scope.ProjectRoot, "diff", "--no-ext-diff", "--no-renames", "--binary", start, scope.CandidateCommit, "--"}
		args = append(args, paths...)
		var err error
		diff, err = gitutil.Command(ctx, args...).Output()
		if err != nil {
			return "", "", fmt.Errorf("generate frozen assignment diff: %w", err)
		}
	}
	file, err := os.CreateTemp(dir, "review-assignment-*.patch")
	if err != nil {
		return "", "", err
	}
	if _, err := file.Write(diff); err != nil {
		_ = file.Close()
		return "", "", err
	}
	if err := file.Close(); err != nil {
		return "", "", err
	}
	return file.Name(), coverageDigest(diff), nil
}
