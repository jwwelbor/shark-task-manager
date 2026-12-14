package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
)

const maxCaptureManifestBytes = 2 * 1024 * 1024

// prepareCaptureDispatch runs only for an explicit parent selection. No dirty
// source paths are guessed from Git or model-authored content.
func (c *RunController) prepareCaptureDispatch(ctx context.Context, stage spawnStage, input DispatchInput) (spawnStage, DispatchInput, error) {
	if !c.captureDispatchEnabled(stage) {
		return c.prepareComparisonOnlyDispatch(ctx, stage, input)
	}
	if !c.bugCodeReviewStructured(stage) {
		return stage, input, fmt.Errorf("explicit review capture requires bug workflow with plan_review and code_review gate_result_v1 contracts")
	}
	runID := gateStageRunID(stage.opts.RunID, stage.key, stage.stageN)
	ctx = withReviewEvaluationRun(context.WithValue(newReviewEvaluation(ctx), reviewWorkPhaseKey{}, "preview"), runID)
	if c.approvedBugPlan == nil {
		return stage, input, fmt.Errorf("capture requires parent-approved repair plan")
	}
	source := captureSourceRoot(stage)
	plan, err := c.resolveStageBugPlan(ctx, stage, input, source)
	if err != nil {
		return stage, input, err
	}
	baseline, ok := acceptedBugReviewBaseline(plan.Evidence)
	if !ok {
		return stage, input, fmt.Errorf("capture requires approved review baseline")
	}
	hash := sha256.Sum256(plan.Bytes)
	credit := c.dispatchReviewCredit().beginEvaluation()
	seed := c.dispatchPredecessorSeed(ctx, stage, baseline, fmt.Sprintf("%x", hash), source, credit)
	comparisonAnchors, err := c.dispatchComparisonSeed(ctx, stage, baseline, source, seed, credit)
	if err != nil {
		return stage, input, err
	}
	comparison, additionalComparisons := splitComparisonAnchors(comparisonAnchors)
	capture, err := prepareParentReviewCapture(ctx, parentCaptureRequest{ProjectRoot: stage.opts.ProjectRoot, WorkingDir: source, SkillDir: os.Getenv("DEEP_REVIEW_SKILL_DIR"), PathsFile: stage.opts.CandidatePathsFile, UnitsFile: stage.opts.ReviewUnitsFile, RunID: runID, EntityKey: stage.key, SessionID: stage.opts.SessionID, Baseline: baseline, PlanDigest: fmt.Sprintf("%x", hash), Predecessor: seed, Comparison: comparison, AdditionalComparisons: additionalComparisons})
	if err != nil {
		return stage, input, err
	}
	sourceRepo, _, err := candidateRepository(ctx, source)
	if err != nil {
		return stage, input, err
	}
	previewPath, err := c.prepareDispatchPreview(ctx, stage, capture, credit)
	if err != nil {
		return stage, input, err
	}
	input.ReviewPreviewPath = previewPath
	input.ReviewPreviewRequired = true
	stage.opts.WorkingDir, input.WorkingDir = capture.WorkingDir, capture.WorkingDir
	scopePath := filepath.Join(capture.RunDir, "capture-scope.json")
	input.Env = append(input.Env, "REVIEW_SOURCE_METADATA="+capture.MetadataPath, "REVIEW_PARENT_CAPTURE_SCOPE="+scopePath, "REVIEW_PARENT_CAPTURE_RECEIPT="+filepath.Join(capture.RunDir, "capture-receipt.json"), "REVIEW_PARENT_PREVIEW_PATH="+previewPath, "REVIEW_PARENT_PREVIEW_REQUIRED=1")
	input.Instruction += "\n\nThe parent prepared the frozen review candidate. Use the exact scope JSON at " + scopePath + " and the current snapshot worktree; preserve its bytes in the report. Before reviewer launch run adaptive_review.py validate-scope with --scope-file, --project-root, --source-root and --preview-file \"$REVIEW_PARENT_PREVIEW_PATH\"; include --shark-project-root when nested. Pass its independently verified capture_binding, review_preview and review_assignments fields to native workflow, or use the same validated per-angle assignments for host dispatch. Set review_preview_required: true. If the preview is unavailable or invalid, omit review_preview, review_assignments and carry_units and review all files fresh; an invalid capture stops the review. The parent source project is " + sourceRepo + "; use it for --source-root. Source may change independently during review.\n"
	return stage, input, nil
}

func splitComparisonAnchors(anchors []*reviewPredecessorSeed) (*reviewPredecessorSeed, []*reviewPredecessorSeed) {
	if len(anchors) == 0 {
		return nil, nil
	}
	return anchors[0], anchors[1:]
}

func (c *RunController) prepareDispatchPreview(ctx context.Context, stage spawnStage, capture parentCaptureResult, credit *bugCredit) (string, error) {
	preview, err := c.previewOrFresh(ctx, stage, capture, credit)
	if err != nil {
		return "", err
	}
	if err := preparePreviewAssignments(ctx, capture, preview); err != nil {
		return "", err
	}
	return writeDispatchPreview(capture.RunDir, preview)
}

func preparePreviewAssignments(ctx context.Context, capture parentCaptureResult, preview *ReviewPreview) error {
	var scope bugCandidateScope
	if err := decodeReviewJSON(capture.Scope, &scope); err != nil {
		return err
	}
	assignments, err := writeReviewAssignments(ctx, scope, preview, capture.RunDir)
	if err == nil {
		preview.Assignments = assignments
	}
	return err
}

func writeDispatchPreview(dir string, preview *ReviewPreview) (string, error) {
	previewJSON, err := json.Marshal(preview)
	if err != nil {
		return "", err
	}
	previewFile, err := os.CreateTemp(dir, "review-preview-*.json")
	if err != nil {
		return "", fmt.Errorf("write advisory review preview: %w", err)
	}
	previewPath := previewFile.Name()
	if _, err := previewFile.Write(previewJSON); err != nil {
		_ = previewFile.Close()
		_ = os.Remove(previewPath)
		return "", fmt.Errorf("write advisory review preview: %w", err)
	}
	if err := previewFile.Close(); err != nil {
		_ = os.Remove(previewPath)
		return "", fmt.Errorf("close advisory review preview: %w", err)
	}
	return previewPath, nil
}

func hasExplicitCaptureInput(opts RunOptions) bool {
	return opts.CandidatePathsFile != "" || opts.ReviewUnitsFile != ""
}

// ValidateExplicitCapturePrerequisites verifies that when --candidate-paths-file
// or --review-units-file is supplied, DEEP_REVIEW_SKILL_DIR identifies a valid
// installation and the supplied files decode cleanly within bounded regular-file limits.
func ValidateExplicitCapturePrerequisites(ctx context.Context, skillDir, pathsFile, unitsFile string) error {
	if pathsFile == "" && unitsFile == "" {
		return nil
	}
	if _, err := resolveCaptureSkill(ctx, skillDir); err != nil {
		return err
	}
	if pathsFile != "" {
		if _, err := readExplicitCandidatePathsFile(pathsFile); err != nil {
			return err
		}
	}
	if unitsFile != "" {
		if _, err := readExplicitReviewUnitsFile(unitsFile); err != nil {
			return err
		}
	}
	return nil
}

func readExplicitCandidatePathsFile(path string) ([]byte, error) {
	data, err := gaterun.ReadBoundedRegularFile(path, maxCaptureManifestBytes)
	if err != nil {
		return nil, fmt.Errorf("candidate paths file unavailable or too large: %w", err)
	}
	if _, err := parseCandidatePaths(data, ""); err != nil {
		return nil, err
	}
	return data, nil
}

func readExplicitReviewUnitsFile(path string) ([]byte, error) {
	data, err := gaterun.ReadBoundedRegularFile(path, maxCaptureManifestBytes)
	if err != nil {
		return nil, fmt.Errorf("review units file unavailable or too large: %w", err)
	}
	if strings.TrimSpace(string(data)) == "" {
		return nil, fmt.Errorf("invalid parent review unit manifest")
	}
	if _, err := parsePreviewProposals(data); err != nil {
		return nil, err
	}
	return data, nil
}

func (c *RunController) validateExplicitCaptureRun(ctx context.Context, opts RunOptions, currentStatus string) error {
	if !hasExplicitCaptureInput(opts) {
		return nil
	}
	if opts.DryRun {
		return fmt.Errorf("explicit capture options cannot be combined with dry-run")
	}
	if opts.EntityType != "bug" {
		return fmt.Errorf("explicit capture options require a bug entity")
	}
	if c.workflowSvc.ForLevel("bug").NormalizeStatus(currentStatus) != "code_review" {
		return fmt.Errorf("explicit capture options require bug status code_review (got %s)", currentStatus)
	}
	if !c.bugCodeReviewStructured(spawnStage{stageRun: stageRun{status: currentStatus, opts: opts}}) {
		return fmt.Errorf("explicit review capture requires bug workflow with plan_review and code_review gate_result_v1 contracts")
	}
	return ValidateExplicitCapturePrerequisites(ctx, os.Getenv("DEEP_REVIEW_SKILL_DIR"), opts.CandidatePathsFile, opts.ReviewUnitsFile)
}

func (c *RunController) captureDispatchEnabled(stage spawnStage) bool {
	if stage.opts.EntityType != "bug" || c.workflowSvc == nil ||
		c.workflowSvc.ForLevel("bug").NormalizeStatus(stage.status) != "code_review" {
		return false
	}
	if hasExplicitCaptureInput(stage.opts) {
		return true
	}
	return c.bugCodeReviewStructured(stage) && os.Getenv("DEEP_REVIEW_SKILL_DIR") != ""
}

func (c *RunController) captureDispatchPreview(ctx context.Context, stage spawnStage, capture parentCaptureResult, credit *bugCredit) (*ReviewPreview, error) {
	if c.gateIngest == nil || c.gateIngest.Coordinator == nil {
		return nil, fmt.Errorf("parent preview readers unavailable")
	}
	if credit == nil {
		return nil, fmt.Errorf("parent preview readers unavailable")
	}
	return previewBugReviewWithCredit(ctx, stage.opts.ProjectRoot, gateStageRunID(stage.opts.RunID, stage.key, stage.stageN), stage.key, credit)
}

func (c *RunController) previewOrFresh(ctx context.Context, stage spawnStage, capture parentCaptureResult, credit *bugCredit) (*ReviewPreview, error) {
	preview, err := c.captureDispatchPreview(ctx, stage, capture, credit)
	if err != nil {
		return fullFreshCapturePreview(ctx, stage, capture)
	}
	return preview, nil
}

func (c *RunController) resolveStageBugPlan(ctx context.Context, stage spawnStage, input DispatchInput, source string) (ApprovedPlan, error) {
	if input.approvedPlan != nil {
		return *input.approvedPlan, nil
	}
	return c.approvedBugPlan(ctx, stage.key, source)
}

func (c *RunController) bugCodeReviewStructured(stage spawnStage) bool {
	if stage.opts.EntityType != "bug" || c.workflowSvc == nil {
		return false
	}
	bug := c.workflowSvc.ForLevel("bug")
	resolvedStatus := bug.NormalizeStatus(stage.status)
	wf := bug.GetWorkflow()
	return resolvedStatus == "code_review" &&
		BugNeedsApprovedPlan(resolvedStatus) &&
		wf.GetResultContract("plan_review") == config.ResultContractGateResultV1 &&
		wf.GetResultContract(resolvedStatus) == config.ResultContractGateResultV1
}

func captureSourceRoot(stage spawnStage) string {
	if stage.opts.WorkingDir != "" {
		return stage.opts.WorkingDir
	}
	return stage.opts.ProjectRoot
}

func (c *RunController) prepareComparisonOnlyDispatch(ctx context.Context, stage spawnStage, input DispatchInput) (spawnStage, DispatchInput, error) {
	credit := c.dispatchReviewCredit()
	if credit == nil || c.approvedBugPlan == nil || !c.bugCodeReviewStructured(stage) {
		return stage, input, nil
	}
	source := captureSourceRoot(stage)
	plan, err := c.resolveStageBugPlan(ctx, stage, input, source)
	if err != nil {
		return stage, input, err
	}
	baseline, ok := acceptedBugReviewBaseline(plan.Evidence)
	if !ok {
		return stage, input, fmt.Errorf("capture requires approved review baseline")
	}
	runID := gateStageRunID(stage.opts.RunID, stage.key, stage.stageN)
	ctx = withReviewEvaluationRun(context.WithValue(newReviewEvaluation(ctx), reviewWorkPhaseKey{}, "preview"), runID)
	anchors, err := c.dispatchComparisonSeed(ctx, stage, baseline, source, nil, credit.beginEvaluation())
	if err != nil {
		return stage, input, err
	}
	commits := comparisonAnchorCommits(anchors)
	input.Env = replaceComparisonHandoffEnv(input.Env, commits)
	input.Instruction = AppendBugComparisonHandoff(input.Instruction, commits)
	return stage, input, nil
}
