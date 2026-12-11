package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf8"
)

// prepareCaptureDispatch runs only for an explicit parent selection. No dirty
// source paths are guessed from Git or model-authored content.
func (c *RunController) prepareCaptureDispatch(ctx context.Context, stage spawnStage, input DispatchInput) (spawnStage, DispatchInput, error) {
	if !c.captureDispatchEnabled(stage) {
		return stage, input, nil
	}
	ctx = context.WithValue(newReviewEvaluation(ctx), reviewWorkPhaseKey{}, "preview")
	if c.approvedBugPlan == nil {
		return stage, input, fmt.Errorf("capture requires parent-approved repair plan")
	}
	source := stage.opts.WorkingDir
	if source == "" {
		source = stage.opts.ProjectRoot
	}
	plan, err := c.approvedBugPlan(ctx, stage.key, source)
	if err != nil {
		return stage, input, err
	}
	baseline, ok := acceptedBugReviewBaseline(plan.Evidence)
	if !ok {
		return stage, input, fmt.Errorf("capture requires approved review baseline")
	}
	hash := sha256.Sum256(plan.Bytes)
	credit := c.dispatchReviewCredit()
	seed := c.dispatchPredecessorSeed(ctx, stage, baseline, fmt.Sprintf("%x", hash), source, credit)
	capture, err := prepareParentReviewCapture(ctx, parentCaptureRequest{ProjectRoot: stage.opts.ProjectRoot, WorkingDir: source, SkillDir: os.Getenv("DEEP_REVIEW_SKILL_DIR"), PathsFile: stage.opts.CandidatePathsFile, UnitsFile: stage.opts.ReviewUnitsFile, RunID: gateStageRunID(stage.opts.RunID, stage.key, stage.stageN), EntityKey: stage.key, SessionID: stage.opts.SessionID, Baseline: baseline, PlanDigest: fmt.Sprintf("%x", hash), Predecessor: seed})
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
	if err := json.Unmarshal(capture.Scope, &scope); err != nil {
		return err
	}
	assignments, err := writeReviewAssignments(ctx, scope, preview, capture.RunDir)
	if err == nil {
		preview.Assignments = assignments
	}
	return err
}

func writeDispatchPreview(dir string, preview *ReviewPreview) (string, error) {
	if err := validatePreviewPathEncoding(preview); err != nil {
		return "", err
	}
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

func validatePreviewPathEncoding(preview *ReviewPreview) error {
	for _, unit := range preview.Units {
		if !utf8.ValidString(unit.Path) {
			return fmt.Errorf("preview path is not valid UTF-8")
		}
	}
	for _, units := range preview.CarryUnits {
		if err := validatePreviewUnitEncoding(units); err != nil {
			return err
		}
	}
	return nil
}

func validatePreviewUnitEncoding(units []bugCarriedUnit) error {
	for _, unit := range units {
		if !utf8.ValidString(string(unit.Path)) {
			return fmt.Errorf("preview path is not valid UTF-8")
		}
		for _, input := range unit.Inputs {
			if !utf8.ValidString(input) {
				return fmt.Errorf("preview input is not valid UTF-8")
			}
		}
	}
	return nil
}

func (c *RunController) captureDispatchEnabled(stage spawnStage) bool {
	return stage.opts.EntityType == "bug" && (stage.opts.CandidatePathsFile != "" || os.Getenv("DEEP_REVIEW_SKILL_DIR") != "") && c.workflowSvc.ForLevel("bug").NormalizeStatus(stage.status) == "code_review"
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
