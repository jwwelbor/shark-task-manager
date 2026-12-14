package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

var errReviewPredecessorPlan = errors.New("predecessor plan differs")
var errReviewForcedHistory = errors.New("forced transition in review history")
var errReviewPredecessorBaseline = errors.New("predecessor scope differs")

// These are the bounded reopen reasons an operator may see; the underlying
// evidence errors stay internal.
var errReviewUnknownScope = errors.New("unknown finding scope in review history")
var errReviewUnverifiedEvidence = errors.New("invalid predecessor: review evidence could not be verified")

type reviewPredecessorSeed struct {
	RunID           string `json:"run_id"`
	OperationDigest string `json:"operation_digest"`
	Commit          string `json:"commit"`
	Tree            string `json:"tree"`
	SourceCommit    string `json:"source_commit"`
	PlanDigest      string `json:"plan_digest"`
	Baseline        string `json:"baseline"`
	Snapshot        bool   `json:"snapshot"`
}

func capturePredecessorSeed(prior gatepersist.Request, summary bugIntervalSummary) *reviewPredecessorSeed {
	record, exists, err := gaterun.ReadReviewCoverage(prior.RunDir)
	if err != nil || !exists {
		return nil
	}
	_, data, err := readBugEvidence(prior, "bug_review_scope")
	if err != nil {
		return nil
	}
	var scope bugCandidateScope
	if decodeReviewJSON(data, &scope) != nil {
		return nil
	}
	source := scope.CandidateCommit
	if scope.Source != nil {
		if record.CaptureDigest == "" {
			return nil
		}
		source = scope.Source.SourceCommit
	}
	return &reviewPredecessorSeed{RunID: summary.RunID, OperationDigest: summary.Digest, Commit: record.CandidateCommit, Tree: record.CandidateTree, SourceCommit: source, PlanDigest: record.PlanDigest, Baseline: record.Baseline, Snapshot: scope.Source != nil}
}

// latestReviewSeed shares the same applied-event and receipt fold as admission.
// Any uncertainty returns no seed, leaving the caller to perform a full review.
func (c *bugCredit) latestReviewSeed(ctx context.Context, req gatepersist.Request, baseline, plan string) (*reviewPredecessorSeed, error) {
	state, err := c.activeFindingHistory(ctx, req)
	if err != nil {
		return nil, err
	}
	// A force voids only a predecessor it postdates. Without one, an unknown
	// finding scope is the cause to report.
	if state.forced > state.latestAt && (state.latest != nil || !state.unknown) {
		return nil, errReviewForcedHistory
	}
	if state.unknown {
		return nil, state.unknownCause
	}
	if state.latest == nil {
		return nil, fmt.Errorf("no uniquely validated predecessor")
	}
	if state.latest.Baseline != baseline {
		return nil, errReviewPredecessorBaseline
	}
	if state.latest.PlanDigest != plan {
		return nil, errReviewPredecessorPlan
	}
	return state.latest, nil
}

func (c *RunController) dispatchReviewCredit() *bugCredit {
	if c.gateIngest == nil || c.gateIngest.Coordinator == nil {
		return nil
	}
	coordinator := c.gateIngest.Coordinator
	if coordinator.NoteReader == nil || coordinator.History == nil {
		return nil
	}
	wf := c.workflowSvc.ForLevel("bug")
	return &bugCredit{notes: coordinator.NoteReader, history: coordinator.History, normalize: wf.NormalizeStatus, resolve: BugApprovalTargetResolver(wf), route: bugOutcomeResolver(wf)}
}

func (c *RunController) dispatchPredecessorSeed(ctx context.Context, stage spawnStage, baseline, plan, source string, credit *bugCredit) *reviewPredecessorSeed {
	if credit == nil {
		return nil
	}
	dir, err := gaterun.RunDir(stage.opts.ProjectRoot, gateStageRunID(stage.opts.RunID, stage.key, stage.stageN))
	if err != nil {
		return nil
	}
	req := gatepersist.Request{RunDir: dir, RunID: gateStageRunID(stage.opts.RunID, stage.key, stage.stageN), Gate: "code_review", EntityKey: stage.key, EntityType: models.EntityTypeBug}
	seed, err := credit.latestReviewSeed(ctx, req, baseline, plan)
	if err != nil || seed == nil || !seed.Snapshot {
		return nil
	}
	if err := verifySeedSource(ctx, source, seed); err != nil {
		return nil
	}
	return seed
}

func (c *RunController) dispatchComparisonSeed(ctx context.Context, stage spawnStage, baseline, source string, verifiedCarry *reviewPredecessorSeed, credit *bugCredit) ([]*reviewPredecessorSeed, error) {
	if credit == nil {
		return nil, nil
	}
	runID := gateStageRunID(stage.opts.RunID, stage.key, stage.stageN)
	dir, err := gaterun.RunDir(stage.opts.ProjectRoot, runID)
	if err != nil {
		return nil, err
	}
	req := gatepersist.Request{RunDir: dir, RunID: runID, Gate: "code_review", EntityKey: stage.key, EntityType: models.EntityTypeBug}
	anchor, err := credit.latestComparisonAnchor(ctx, req, baseline)
	if err != nil {
		return nil, err
	}
	if !anchor.required || anchor.seed == nil {
		return nil, nil
	}
	anchors := append([]*reviewPredecessorSeed{anchor.seed}, anchor.additional...)
	for _, seed := range anchors {
		if sameVerifiedSnapshotSource(seed, verifiedCarry) {
			continue
		}
		if err := verifyComparisonSource(ctx, source, seed); err != nil {
			return nil, fmt.Errorf("%w: %w", errReviewComparisonUnverified, err)
		}
	}
	return anchors, nil
}

func sameVerifiedSnapshotSource(seed, verifiedCarry *reviewPredecessorSeed) bool {
	return verifiedCarry != nil && seed != nil && seed.Snapshot && seed.Commit == verifiedCarry.Commit && seed.SourceCommit == verifiedCarry.SourceCommit
}

func verifyComparisonSource(ctx context.Context, source string, seed *reviewPredecessorSeed) error {
	if seed.Snapshot {
		return verifySeedSource(ctx, source, seed)
	}
	run := func(args ...string) ([]byte, error) {
		return gitutil.Command(ctx, append([]string{"-c", "core.fsmonitor=false", "-C", source}, args...)...).Output()
	}
	if _, err := run("cat-file", "-e", seed.Commit+"^{commit}"); err != nil {
		return err
	}
	head, err := run("rev-parse", "HEAD")
	if err != nil {
		return err
	}
	_, err = run("merge-base", "--is-ancestor", seed.Commit, strings.TrimSpace(string(head)))
	return err
}

func verifySeedSource(ctx context.Context, source string, seed *reviewPredecessorSeed) error {
	run := func(args ...string) ([]byte, error) {
		return gitutil.Command(ctx, append([]string{"-c", "core.fsmonitor=false", "-C", source}, args...)...).Output()
	}
	prev := bugCandidateScope{CandidateCommit: seed.Commit, Source: &bugSourceSnapshot{SourceCommit: seed.SourceCommit}}
	if err := verifyCaptureParent(prev, run); err != nil {
		return err
	}
	head, err := run("rev-parse", "HEAD")
	if err != nil {
		return err
	}
	_, err = run("merge-base", "--is-ancestor", seed.SourceCommit, strings.TrimSpace(string(head)))
	return err
}
