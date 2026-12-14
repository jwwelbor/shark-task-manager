package runner

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
)

type parentCaptureRequest struct {
	ProjectRoot, WorkingDir, SkillDir, PathsFile, UnitsFile string
	RunID, EntityKey, SessionID, Baseline, PlanDigest       string
	Predecessor, Comparison                                 *reviewPredecessorSeed
	AdditionalComparisons                                   []*reviewPredecessorSeed
}

func effectiveCaptureComparison(req parentCaptureRequest) *reviewPredecessorSeed {
	if req.Comparison != nil {
		return req.Comparison
	}
	return req.Predecessor
}

func comparisonAnchorsForCapture(req parentCaptureRequest) []*reviewPredecessorSeed {
	primary := effectiveCaptureComparison(req)
	if primary == nil {
		return nil
	}
	anchors := make([]*reviewPredecessorSeed, 0, 1+len(req.AdditionalComparisons))
	anchors = append(anchors, primary)
	return append(anchors, req.AdditionalComparisons...)
}

type parentCaptureResult struct {
	WorkingDir, RunDir, MetadataPath string
	Scope                            []byte
}

func prepareParentReviewCapture(ctx context.Context, req parentCaptureRequest) (parentCaptureResult, error) {
	var result parentCaptureResult
	skill, err := resolveCaptureSkill(ctx, req.SkillDir)
	if err != nil {
		return result, err
	}
	root, relative, err := candidateRepository(ctx, req.WorkingDir)
	if err != nil {
		return result, err
	}
	pathsData, paths, runDir, err := captureSelection(ctx, req, skill, relative)
	if err != nil {
		return result, err
	}
	result.RunDir = runDir
	units, err := parentCaptureUnits(req.UnitsFile, runDir)
	if err != nil {
		return result, err
	}
	retained, exists, err := reuseParentCapture(ctx, req, runDir, root, relative)
	if captureRetryFinished(exists, err) {
		return retained, err
	}
	if partial, ok, pErr := reusePartialCaptureWorktree(ctx, root, relative, runDir, paths); ok || pErr != nil {
		if pErr != nil {
			return result, pErr
		}
		result.WorkingDir, result.MetadataPath = partial.WorkingDir, partial.MetadataPath
		return result, completeParentCapture(ctx, req, skill, root, &result, pathsData, units)
	}
	return prepareNewCaptureSnapshot(ctx, req, skill, root, relative, result, pathsData, paths, units)
}

func prepareNewCaptureSnapshot(ctx context.Context, req parentCaptureRequest, skill, root, relative string, result parentCaptureResult, pathsData []byte, paths []string, units []byte) (parentCaptureResult, error) {
	temp, err := os.MkdirTemp("", "shark-review-capture-")
	if err != nil {
		return result, err
	}
	snapshot, metadata := filepath.Join(temp, "snapshot"), filepath.Join(temp, "source.json")
	keep := false
	defer func() {
		if !keep {
			_ = gitutil.Command(context.WithoutCancel(ctx), "-C", root, "worktree", "remove", "--force", snapshot).Run()
			_ = os.RemoveAll(temp)
		}
	}()
	args := []string{filepath.Join(skill, "scripts", "prepare_candidate.py"), "--project-root", root, "--shark-project-root", req.WorkingDir, "--destination", snapshot, "--metadata-file", metadata, "--"}
	args = append(args, paths...)
	cmd := exec.CommandContext(ctx, "python3", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return result, fmt.Errorf("prepare review snapshot: %w: %s", err, strings.TrimSpace(string(out)))
	}
	result.WorkingDir, result.MetadataPath = filepath.Join(snapshot, relative), metadata
	if err := completeParentCapture(ctx, req, skill, root, &result, pathsData, units); err != nil {
		return result, err
	}
	keep = true
	return result, nil
}

func captureDiff(ctx context.Context, skill, working, metadata string, req parentCaptureRequest) ([]byte, error) {
	cmd := exec.CommandContext(ctx, filepath.Join(skill, "scripts", "get_diff.sh"))
	cmd.Dir = working
	cmd.Env = reviewCaptureEnv(req, working, metadata)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("capture review diff: %w", err)
	}
	return out, nil
}

func retainParentCapture(req parentCaptureRequest, sourceRoot string, scope bugCandidateScope, result parentCaptureResult, paths, units, source []byte) error {
	if _, err := gaterun.CreateCapturePaths(result.RunDir, paths); err != nil {
		return err
	}
	if _, err := gaterun.CreateCaptureUnits(result.RunDir, units); err != nil {
		return err
	}
	if _, err := gaterun.CreateCaptureSource(result.RunDir, source); err != nil {
		return err
	}
	if _, err := gaterun.CreateCaptureScope(result.RunDir, result.Scope); err != nil {
		return err
	}
	receipt := gaterun.CaptureReceipt{Version: 1, RunID: req.RunID, EntityKey: req.EntityKey, EntityType: "bug", SessionID: req.SessionID, Gate: "code_review", SourceStatus: "code_review", SourceRoot: scope.Source.SourceRoot, CandidateRoot: scope.ProjectRoot, SourceCommit: scope.Source.SourceCommit, CandidateCommit: scope.CandidateCommit, CandidateTree: scope.CandidateTree, Baseline: scope.BaseCommit, PlanDigest: scope.RepairPlanSHA256, ScopeDigest: coverageDigest(result.Scope), PathsDigest: coverageDigest(paths), IndexDigest: scope.Source.SelectedIndexSHA256, InventoryDigest: scope.Source.SourceInventorySHA256, UnitsDigest: coverageDigest(units), SelectionExplicit: req.PathsFile != ""}
	attachCapturePredecessors(&receipt, req)
	_, err := gaterun.CreateCaptureReceipt(result.RunDir, receipt)
	return err
}

func validateCapturedScopeAndComparison(ctx context.Context, req parentCaptureRequest, sourceRoot string, scopeData []byte) (bugCandidateScope, error) {
	var scope bugCandidateScope
	if err := decodeReviewJSON(scopeData, &scope); err != nil || scope.Source == nil {
		return scope, fmt.Errorf("captured snapshot metadata unavailable")
	}
	if scope.Source.SourceRoot != sourceRoot || scope.BaseCommit != req.Baseline || scope.RepairPlanSHA256 != req.PlanDigest {
		return scope, fmt.Errorf("captured snapshot binding mismatch")
	}
	return scope, verifyCapturedComparisonAncestry(ctx, comparisonAnchorsForCapture(req), scope)
}

func verifyCapturedComparisonAncestry(ctx context.Context, anchors []*reviewPredecessorSeed, scope bugCandidateScope) error {
	if len(anchors) == 0 {
		return nil
	}
	if err := matchExpectedComparisonAnchors(anchors, scope); err != nil {
		return err
	}
	for _, comp := range anchors {
		if !comp.Snapshot {
			continue
		}
		previous := bugCandidateScope{CandidateCommit: comp.Commit, Source: &bugSourceSnapshot{SourceCommit: comp.SourceCommit}}
		if err := verifySnapshotSourceAncestry(ctx, scope.ProjectRoot, previous, scope); err != nil {
			return err
		}
	}
	return nil
}

func attachCapturePredecessors(receipt *gaterun.CaptureReceipt, req parentCaptureRequest) {
	if p := req.Predecessor; p != nil {
		receipt.PredecessorRun, receipt.PredecessorOperation = p.RunID, p.OperationDigest
		receipt.PredecessorCommit, receipt.PredecessorTree, receipt.PredecessorSource = p.Commit, p.Tree, p.SourceCommit
	}
	if comp := effectiveCaptureComparison(req); comp != nil {
		receipt.ComparisonRun, receipt.ComparisonOperation = comp.RunID, comp.OperationDigest
		receipt.ComparisonCommit, receipt.ComparisonTree, receipt.ComparisonSource = comp.Commit, comp.Tree, comp.SourceCommit
	}
	for _, extra := range req.AdditionalComparisons {
		receipt.AdditionalComparisons = append(receipt.AdditionalComparisons, gaterun.CaptureComparisonRef{
			RunID: extra.RunID, OperationDigest: extra.OperationDigest, Commit: extra.Commit, Tree: extra.Tree, SourceCommit: extra.SourceCommit,
		})
	}
}

// With no explicit selection only an already-clean committed candidate may be
// captured; get_diff fails on dirty or untracked source instead of guessing.
func parentCapturePaths(ctx context.Context, req parentCaptureRequest, skill string) ([]byte, error) {
	if req.PathsFile == "" {
		data, exists, err := existingImplicitCapturePaths(req)
		if captureRetryFinished(exists, err) {
			return data, err
		}
	}
	if req.PathsFile != "" {
		return readExplicitCandidatePathsFile(req.PathsFile)
	}
	data, err := captureDiff(ctx, skill, req.WorkingDir, "", req)
	if err != nil {
		return nil, fmt.Errorf("explicit candidate paths required for dirty source: %w", err)
	}
	var scope bugCandidateScope
	if err := decodeReviewJSON(data, &scope); err != nil || len(scope.ChangedFiles) == 0 {
		return nil, fmt.Errorf("committed candidate manifest unavailable")
	}
	quoted := make([]string, 0, len(scope.ChangedFiles))
	for _, path := range scope.ChangedFiles {
		quoted = append(quoted, quoteReviewGitPath(path))
	}
	return []byte("[" + strings.Join(quoted, ",") + "]"), nil
}

func reviewCaptureEnv(req parentCaptureRequest, working, metadata string) []string {
	blocked := []string{"REVIEW_BASE=", "REVIEW_PLAN_SHA256=", "REVIEW_SOURCE_METADATA=", "REVIEW_SHARK_PROJECT_ROOT=", "REVIEW_PREDECESSOR_COMMIT=", "REVIEW_ADDITIONAL_PREDECESSOR_COMMITS="}
	env := make([]string, 0, len(os.Environ())+6)
	for _, item := range os.Environ() {
		skip := false
		for _, key := range blocked {
			if strings.HasPrefix(item, key) {
				skip = true
				break
			}
		}
		if !skip {
			env = append(env, item)
		}
	}
	env = append(env, "REVIEW_BASE="+req.Baseline, "REVIEW_PLAN_SHA256="+req.PlanDigest, "REVIEW_SOURCE_METADATA="+metadata, "REVIEW_SHARK_PROJECT_ROOT="+working)
	if comp := effectiveCaptureComparison(req); comp != nil {
		env = append(env, "REVIEW_PREDECESSOR_COMMIT="+comp.Commit)
	}
	if len(req.AdditionalComparisons) > 0 {
		commits := make([]string, 0, len(req.AdditionalComparisons))
		for _, extra := range req.AdditionalComparisons {
			commits = append(commits, extra.Commit)
		}
		env = append(env, "REVIEW_ADDITIONAL_PREDECESSOR_COMMITS="+strings.Join(commits, ","))
	}
	return env
}

func captureSelection(ctx context.Context, req parentCaptureRequest, skill, relative string) ([]byte, []string, string, error) {
	prefix, err := reviewRuntimePrefix(filepath.ToSlash(relative))
	if err != nil {
		return nil, nil, "", err
	}
	data, err := parentCapturePaths(ctx, req, skill)
	if err != nil {
		return nil, nil, "", err
	}
	paths, err := parseCandidatePaths(data, prefix)
	if err != nil {
		return nil, nil, "", err
	}
	dir, err := gaterun.RunDir(req.ProjectRoot, req.RunID)
	if err != nil {
		return nil, nil, "", err
	}
	if err := verifyCompatibleSidecar(dir, gaterun.ReadCapturePaths, data, "capture retry paths conflict"); err != nil {
		return nil, nil, "", err
	}
	return data, paths, dir, nil
}

func parentCaptureUnits(path, runDir string) ([]byte, error) {
	data := []byte("{}")
	if path != "" {
		var err error
		data, err = readExplicitReviewUnitsFile(path)
		if err != nil {
			return nil, err
		}
	} else if _, err := parsePreviewProposals(data); err != nil {
		return nil, err
	}
	if err := verifyCompatibleSidecar(runDir, gaterun.ReadCaptureUnits, data, "capture retry units conflict"); err != nil {
		return nil, err
	}
	return data, nil
}

func verifyCompatibleSidecar(dir string, read func(string) ([]byte, bool, error), data []byte, conflict string) error {
	existing, exists, err := read(dir)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	if !bytes.Equal(existing, data) {
		return fmt.Errorf("%s", conflict)
	}
	return nil
}

func completeParentCapture(ctx context.Context, req parentCaptureRequest, skill, root string, result *parentCaptureResult, paths, units []byte) error {
	var err error
	result.Scope, err = captureDiff(ctx, skill, result.WorkingDir, result.MetadataPath, req)
	if err != nil {
		return err
	}
	var selected reviewGitPaths
	if err := decodeReviewJSON(paths, &selected); err != nil {
		return err
	}
	if err := verifyPreReceiptSnapshot(ctx, root, result.Scope, []string(selected)); err != nil {
		return err
	}
	scope, err := validateCapturedScopeAndComparison(ctx, req, root, result.Scope)
	if err != nil {
		return err
	}
	source, err := os.ReadFile(result.MetadataPath)
	if err != nil {
		return err
	}
	if err := retainParentCapture(req, root, scope, *result, paths, units, source); err != nil {
		return err
	}
	result.MetadataPath = filepath.Join(result.RunDir, "capture-source.json")
	return nil
}

func existingImplicitCapturePaths(req parentCaptureRequest) ([]byte, bool, error) {
	dir, err := gaterun.ExistingRunDir(req.ProjectRoot, req.RunID)
	if err != nil {
		return nil, false, nil
	}
	receipt, exists, err := gaterun.ReadCaptureReceipt(dir)
	if err != nil || !exists {
		return nil, exists, err
	}
	if receipt.SelectionExplicit {
		return nil, true, fmt.Errorf("capture retry selection mode differs")
	}
	data, exists, err := gaterun.ReadCapturePaths(dir)
	if err != nil || !exists {
		return nil, true, fmt.Errorf("capture retry paths unavailable")
	}
	return data, true, nil
}

func captureRetryFinished(exists bool, err error) bool { return exists || err != nil }
