package runner

import (
	"context"
	"fmt"
	"os"
	"strings"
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

type reviewAngleAssignment struct {
	FreshPaths         []string `json:"fresh_paths"`
	DeltaPaths         []string `json:"delta_paths"`
	SuccessorOnlyPaths []string `json:"successor_only_paths"`
	BaseContext        []string `json:"base_context_paths"`
	DeltaContext       []string `json:"delta_context_paths"`
	BaseDiffPath       string   `json:"base_diff_path"`
	BaseDiffSHA256     string   `json:"base_diff_sha256"`
	DeltaDiffPath      string   `json:"delta_diff_path"`
	DeltaDiffSHA256    string   `json:"delta_diff_sha256"`
}
type reviewAssignments struct {
	RunID       string                           `json:"run_id"`
	ScopeDigest string                           `json:"scope_digest"`
	Angles      map[string]reviewAngleAssignment `json:"angles"`
}

func writeReviewAssignments(ctx context.Context, scope bugCandidateScope, preview *ReviewPreview, dir string) (*reviewAssignments, error) {
	result := &reviewAssignments{RunID: preview.RunID, ScopeDigest: preview.ScopeDigest, Angles: map[string]reviewAngleAssignment{}}
	delta, err := decodeBugSuccessorDelta(scope)
	if err != nil {
		return nil, err
	}
	baseRenames, err := reviewRenameSources(ctx, scope, scope.BaseCommit)
	if err != nil {
		return nil, err
	}
	start := scope.CandidateCommit
	if delta != nil {
		start = delta.PredecessorCommit
	}
	deltaRenames, err := reviewRenameSources(ctx, scope, start)
	if err != nil {
		return nil, err
	}
	var effectiveChanged []string
	if delta != nil {
		effectiveChanged = append(append([]string{}, delta.ChangedFiles...), renamedSourcePaths(delta.ChangedFiles, deltaRenames)...)
	}
	extra := successorOnlyPathsFromChanged(scope.ChangedFiles, effectiveChanged)
	for _, angle := range reviewAngleNames {
		fresh, changed, err := reviewAssignmentPaths(scope, preview, angle)
		if err != nil {
			return nil, err
		}
		successorOnly := make([]string, len(extra))
		copy(successorOnly, extra)
		assignment := reviewAngleAssignment{FreshPaths: append([]string{}, fresh...), DeltaPaths: append([]string{}, changed...), SuccessorOnlyPaths: successorOnly, BaseContext: renamedSourcePaths(fresh, baseRenames), DeltaContext: renamedSourcePaths(changed, deltaRenames)}
		assignment.BaseDiffPath, assignment.BaseDiffSHA256, err = writeAssignmentDiff(ctx, scope, dir, scope.BaseCommit, append(fresh, assignment.BaseContext...))
		if err != nil {
			return nil, err
		}
		assignment.DeltaDiffPath, assignment.DeltaDiffSHA256, err = writeAssignmentDiff(ctx, scope, dir, start, append(changed, assignment.DeltaContext...))
		if err != nil {
			return nil, err
		}
		result.Angles[angle] = assignment
	}
	return result, nil
}

func reviewRenameSources(ctx context.Context, scope bugCandidateScope, start string) (map[string]string, error) {
	args := []string{"-C", scope.ProjectRoot, "diff", "--no-ext-diff", "--name-status", "-z", "--find-renames", start, scope.CandidateCommit}
	data, err := gitutil.Command(ctx, args...).Output()
	if err != nil {
		return nil, fmt.Errorf("read frozen rename context: %w", err)
	}
	parts := strings.Split(string(data), "\x00")
	result := make(map[string]string)
	for i := 0; i < len(parts)-1; {
		status := parts[i]
		i++
		if i >= len(parts)-1 {
			return nil, fmt.Errorf("invalid frozen rename status")
		}
		first := parts[i]
		i++
		if strings.HasPrefix(status, "R") {
			if i >= len(parts)-1 || !utf8.ValidString(first) {
				return nil, fmt.Errorf("rename source is not valid UTF-8")
			}
			result[parts[i]] = first
			i++
		}
	}
	return result, nil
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
