package runner

import (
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
}

func effectiveCaptureComparison(req parentCaptureRequest) *reviewPredecessorSeed {
	if req.Comparison != nil {
		return req.Comparison
	}
	return req.Predecessor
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

func retainParentCapture(req parentCaptureRequest, sourceRoot string, result parentCaptureResult, paths, units []byte) error {
	var scope bugCandidateScope
	if err := decodeReviewJSON(result.Scope, &scope); err != nil || scope.Source == nil {
		return fmt.Errorf("captured snapshot metadata unavailable")
	}
	source := scope.Source
	if source.SourceRoot != sourceRoot || scope.BaseCommit != req.Baseline || scope.RepairPlanSHA256 != req.PlanDigest {
		return fmt.Errorf("captured snapshot binding mismatch")
	}
	if _, err := gaterun.CreateCaptureScope(result.RunDir, result.Scope); err != nil {
		return err
	}
	receipt := gaterun.CaptureReceipt{Version: 1, RunID: req.RunID, EntityKey: req.EntityKey, EntityType: "bug", SessionID: req.SessionID, Gate: "code_review", SourceStatus: "code_review", SourceRoot: source.SourceRoot, CandidateRoot: scope.ProjectRoot, SourceCommit: source.SourceCommit, CandidateCommit: scope.CandidateCommit, CandidateTree: scope.CandidateTree, Baseline: scope.BaseCommit, PlanDigest: scope.RepairPlanSHA256, ScopeDigest: coverageDigest(result.Scope), PathsDigest: coverageDigest(paths), IndexDigest: source.SelectedIndexSHA256, InventoryDigest: source.SourceInventorySHA256, UnitsDigest: coverageDigest(units), SelectionExplicit: req.PathsFile != ""}
	if err := attachCapturePredecessors(&receipt, req, scope); err != nil {
		return err
	}
	_, err := gaterun.CreateCaptureReceipt(result.RunDir, receipt)
	return err
}

func attachCapturePredecessors(receipt *gaterun.CaptureReceipt, req parentCaptureRequest, scope bugCandidateScope) error {
	if p := req.Predecessor; p != nil {
		receipt.PredecessorRun, receipt.PredecessorOperation = p.RunID, p.OperationDigest
		receipt.PredecessorCommit, receipt.PredecessorTree, receipt.PredecessorSource = p.Commit, p.Tree, p.SourceCommit
	}
	comp := effectiveCaptureComparison(req)
	if comp == nil {
		return nil
	}
	receipt.ComparisonRun, receipt.ComparisonOperation = comp.RunID, comp.OperationDigest
	receipt.ComparisonCommit, receipt.ComparisonTree, receipt.ComparisonSource = comp.Commit, comp.Tree, comp.SourceCommit
	if comp.Snapshot {
		previous := bugCandidateScope{CandidateCommit: comp.Commit, Source: &bugSourceSnapshot{SourceCommit: comp.SourceCommit}}
		return verifySnapshotSourceAncestry(context.Background(), scope.ProjectRoot, previous, scope)
	}
	return nil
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
	blocked := []string{"REVIEW_BASE=", "REVIEW_PLAN_SHA256=", "REVIEW_SOURCE_METADATA=", "REVIEW_SHARK_PROJECT_ROOT=", "REVIEW_PREDECESSOR_COMMIT="}
	env := make([]string, 0, len(os.Environ())+4)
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
	created, err := gaterun.CreateCapturePaths(dir, data)
	if err != nil {
		return nil, nil, "", err
	}
	if !created {
		_, exists, err := gaterun.ReadCaptureReceipt(dir)
		if err != nil || !exists {
			return nil, nil, "", fmt.Errorf("capture retry receipt unavailable")
		}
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
	if _, err := gaterun.CreateCaptureUnits(runDir, data); err != nil {
		return nil, err
	}
	return data, nil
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
	source, err := os.ReadFile(result.MetadataPath)
	if err != nil {
		return err
	}
	if _, err := gaterun.CreateCaptureSource(result.RunDir, source); err != nil {
		return err
	}
	result.MetadataPath = filepath.Join(result.RunDir, "capture-source.json")
	return retainParentCapture(req, root, *result, paths, units)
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
