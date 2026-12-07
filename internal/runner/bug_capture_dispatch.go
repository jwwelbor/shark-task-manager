package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// prepareCaptureDispatch runs only for an explicit parent selection. No dirty
// source paths are guessed from Git or model-authored content.
func (c *RunController) prepareCaptureDispatch(ctx context.Context, stage spawnStage, input DispatchInput) (spawnStage, DispatchInput, error) {
	if !c.captureDispatchEnabled(stage) {
		return stage, input, nil
	}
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
	seed := c.dispatchPredecessorSeed(ctx, stage, baseline, fmt.Sprintf("%x", hash), source)
	capture, err := prepareParentReviewCapture(ctx, parentCaptureRequest{ProjectRoot: stage.opts.ProjectRoot, WorkingDir: source, SkillDir: os.Getenv("DEEP_REVIEW_SKILL_DIR"), PathsFile: stage.opts.CandidatePathsFile, UnitsFile: stage.opts.ReviewUnitsFile, RunID: gateStageRunID(stage.opts.RunID, stage.key, stage.stageN), EntityKey: stage.key, SessionID: stage.opts.SessionID, Baseline: baseline, PlanDigest: fmt.Sprintf("%x", hash), Predecessor: seed})
	if err != nil {
		return stage, input, err
	}
	sourceRepo, _, err := candidateRepository(ctx, source)
	if err != nil {
		return stage, input, err
	}
	preview, err := c.previewOrFresh(ctx, stage, capture)
	if err != nil {
		return stage, input, err
	}
	previewPath, err := writeDispatchPreview(capture.RunDir, preview)
	if err != nil {
		return stage, input, err
	}
	input.ReviewPreviewPath = previewPath
	input.ReviewPreviewRequired = true
	stage.opts.WorkingDir, input.WorkingDir = capture.WorkingDir, capture.WorkingDir
	scopePath := filepath.Join(capture.RunDir, "capture-scope.json")
	input.Env = append(input.Env, "REVIEW_SOURCE_METADATA="+capture.MetadataPath, "REVIEW_PARENT_CAPTURE_SCOPE="+scopePath, "REVIEW_PARENT_CAPTURE_RECEIPT="+filepath.Join(capture.RunDir, "capture-receipt.json"), "REVIEW_PARENT_PREVIEW_PATH="+previewPath, "REVIEW_PARENT_PREVIEW_REQUIRED=1")
	input.Instruction += "\n\nThe parent prepared the frozen review candidate. Use the exact scope JSON at " + scopePath + " and the current snapshot worktree for this review; preserve its bytes when retaining the scope. Set review_preview_required: true in native workflow args. Read the parent preview JSON at REVIEW_PARENT_PREVIEW_PATH and pass it as review_preview. If it is unavailable or invalid, omit review_preview and carry_units and review all files fresh. The parent source project is " + sourceRepo + "; pass this trusted source to report validation. Source may change independently during review.\n"
	return stage, input, nil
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

func (c *RunController) captureDispatchEnabled(stage spawnStage) bool {
	return stage.opts.EntityType == "bug" && (stage.opts.CandidatePathsFile != "" || os.Getenv("DEEP_REVIEW_SKILL_DIR") != "") && c.workflowSvc.ForLevel("bug").NormalizeStatus(stage.status) == "code_review"
}

func (c *RunController) captureDispatchPreview(ctx context.Context, stage spawnStage, capture parentCaptureResult) (*ReviewPreview, error) {
	if c.gateIngest == nil || c.gateIngest.Coordinator == nil {
		return nil, fmt.Errorf("parent preview readers unavailable")
	}
	coord := c.gateIngest.Coordinator
	wf := c.workflowSvc.ForLevel("bug")
	return PreviewBugReview(ctx, stage.opts.ProjectRoot, gateStageRunID(stage.opts.RunID, stage.key, stage.stageN), stage.key, coord.NoteReader, coord.History, wf)
}

func (c *RunController) previewOrFresh(ctx context.Context, stage spawnStage, capture parentCaptureResult) (*ReviewPreview, error) {
	preview, err := c.captureDispatchPreview(ctx, stage, capture)
	if err != nil {
		return fullFreshCapturePreview(ctx, stage, capture)
	}
	return preview, nil
}
