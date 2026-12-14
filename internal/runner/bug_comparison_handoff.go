package runner

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// ResolveBugComparisonAnchors resolves and verifies the parent-owned predecessor
// comparison commits required at code_review admission when no native capture ran.
func ResolveBugComparisonAnchors(
	ctx context.Context,
	projectRoot, sourceDir, key string,
	plan ApprovedPlan,
	notes gatepersist.NoteReader,
	history gatepersist.HistoryReader,
	wf *workflow.Service,
) ([]string, error) {
	if notes == nil || history == nil || wf == nil {
		return nil, nil
	}
	baseline, ok := acceptedBugReviewBaseline(plan.Evidence)
	if !ok {
		return nil, fmt.Errorf("approved review baseline unavailable")
	}
	repoRoot, relativeProject, err := candidateRepository(ctx, projectRoot)
	if err != nil {
		return nil, err
	}
	source := sourceDir
	if source == "" {
		source = projectRoot
	}
	credit := (&bugCredit{
		notes:     notes,
		history:   history,
		normalize: wf.NormalizeStatus,
		resolve:   BugApprovalTargetResolver(wf),
		route:     bugOutcomeResolver(wf),
	}).beginEvaluation()
	req := gatepersist.Request{
		RunDir:     filepath.Join(repoRoot, relativeProject, ".shark", "runs", "comparison-handoff"),
		Gate:       "code_review",
		EntityKey:  key,
		EntityType: models.EntityTypeBug,
	}
	anchor, err := credit.latestComparisonAnchor(ctx, req, baseline)
	if err != nil || !anchor.required || anchor.seed == nil {
		return nil, err
	}
	anchors := append([]*reviewPredecessorSeed{anchor.seed}, anchor.additional...)
	return verifyAndCollectAnchors(ctx, source, anchors)
}

func verifyAndCollectAnchors(ctx context.Context, source string, anchors []*reviewPredecessorSeed) ([]string, error) {
	for _, seed := range anchors {
		if err := verifyComparisonSource(ctx, source, seed); err != nil {
			return nil, fmt.Errorf("%w: %w", errReviewComparisonUnverified, err)
		}
	}
	return comparisonAnchorCommits(anchors), nil
}

func comparisonAnchorCommits(anchors []*reviewPredecessorSeed) []string {
	commits := make([]string, 0, len(anchors))
	for _, seed := range anchors {
		if seed != nil && seed.Commit != "" {
			commits = append(commits, seed.Commit)
		}
	}
	return commits
}

// ComparisonHandoffEnv returns REVIEW_PREDECESSOR_COMMIT and
// REVIEW_ADDITIONAL_PREDECESSOR_COMMITS environment bindings for commits.
func ComparisonHandoffEnv(commits []string) []string {
	if len(commits) == 0 {
		return nil
	}
	env := []string{"REVIEW_PREDECESSOR_COMMIT=" + commits[0]}
	if len(commits) > 1 {
		env = append(env, "REVIEW_ADDITIONAL_PREDECESSOR_COMMITS="+strings.Join(commits[1:], ","))
	}
	return env
}

// ReplaceComparisonHandoffEnv sets comparison handoff environment bindings and
// explicitly clears stale predecessor variables from inherited environments.
func ReplaceComparisonHandoffEnv(env, commits []string) []string {
	filtered := make([]string, 0, len(env)+2)
	for _, entry := range env {
		if strings.HasPrefix(entry, "REVIEW_PREDECESSOR_COMMIT=") || strings.HasPrefix(entry, "REVIEW_ADDITIONAL_PREDECESSOR_COMMITS=") {
			continue
		}
		filtered = append(filtered, entry)
	}
	primary, additional := "", ""
	if len(commits) > 0 {
		primary = commits[0]
	}
	if len(commits) > 1 {
		additional = strings.Join(commits[1:], ",")
	}
	return append(filtered, "REVIEW_PREDECESSOR_COMMIT="+primary, "REVIEW_ADDITIONAL_PREDECESSOR_COMMITS="+additional)
}

// AppendBugComparisonHandoff adds parent-verified predecessor comparison anchors
// so full-fresh Rider and non-capture host reviews include required successor_delta.
func AppendBugComparisonHandoff(prompt string, commits []string) string {
	if len(commits) == 0 {
		return prompt
	}
	extra := "\n- Unset REVIEW_ADDITIONAL_PREDECESSOR_COMMITS if inherited from an earlier run."
	if len(commits) > 1 {
		extra = "\n- REVIEW_ADDITIONAL_PREDECESSOR_COMMITS=" + strings.Join(commits[1:], ",")
	}
	return fmt.Sprintf(
		"%s\nThe parent verified required comparison predecessor anchors for this successor review (carry remains parent-owned):\n- REVIEW_PREDECESSOR_COMMIT=%s%s\nExport these exact environment variables alongside REVIEW_BASE and REVIEW_PLAN_SHA256 before running get_diff.sh or prepare_candidate.py so successor_delta and every successor_only_paths path are captured and inspected in reviewed_files.\n",
		prompt, commits[0], extra,
	)
}

func isSnapshotPredecessorAncestor(prior, candidate string, run bugGitRunner) bool {
	subject, err := run("log", "-1", "--format=%s", prior)
	if err != nil || strings.TrimSpace(string(subject)) != "Shark isolated review snapshot v1" {
		return false
	}
	parentsRaw, err := run("rev-list", "--parents", "-n", "1", prior)
	if err != nil {
		return false
	}
	parents := strings.Fields(string(parentsRaw))
	if len(parents) != 2 {
		return false
	}
	_, err = run("merge-base", "--is-ancestor", parents[1], candidate)
	return err == nil
}
