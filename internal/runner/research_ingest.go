package runner

import (
	"context"
	"fmt"
	"os"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// ResearchSelection is the parent's selection of a checkout for a non-bug
// structured result. Binding is a checkout the caller already bound. Gated
// tells the ingester that the supplied GateIngestRequest.WorkingDir must be
// bound because the step can consume a research report.
type ResearchSelection struct {
	Binding *checkout.Binding
	Gated   bool
}

// IngestSelectedGateResult ingests a structured result for a run whose
// research report may live in a selected checkout. The run's identity owns the
// binding: a fresh run binds once and persists it before the result becomes
// recoverable, and a replay opens only the persisted registration. It never
// binds a replacement registration for an existing run.
func IngestSelectedGateResult(ctx context.Context, req GateIngestRequest, sel ResearchSelection) (*GateIngestResult, error) {
	return IngestSelectedGateResultWithPreparation(ctx, req, sel, nil)
}

// IngestSelectedGateResultWithPreparation runs prepare only after the selected
// checkout has been validated. For a bound checkout, preparation runs while
// its registration lock is held and before the dependency or result is saved.
// It is intended for host-owned envelope enrichment that must not happen for
// an invalid checkout selection.
func IngestSelectedGateResultWithPreparation(ctx context.Context, req GateIngestRequest, sel ResearchSelection, prepare func() ([]byte, error)) (*GateIngestResult, error) {
	bound, err := researchIngestContext(ctx, req, sel)
	if err != nil {
		return nil, fmt.Errorf("gate ingestion: %w", err)
	}
	binding := checkout.FromContext(bound)
	if binding == nil {
		if err := prepareResearchEnvelope(&req, prepare); err != nil {
			return nil, err
		}
		return IngestGateResult(bound, req)
	}
	return ingestResearchUnderCheckoutLock(bound, req, *binding, prepare)
}

func prepareResearchEnvelope(req *GateIngestRequest, prepare func() ([]byte, error)) error {
	if prepare == nil {
		return nil
	}
	data, err := prepare()
	if err != nil {
		return err
	}
	req.EnvelopeBytes = data
	return nil
}

func researchIngestContext(ctx context.Context, req GateIngestRequest, sel ResearchSelection) (context.Context, error) {
	if req.EntityType == models.EntityTypeBug {
		return ctx, nil
	}
	runDir, err := gaterun.RunDir(req.ProjectRoot, req.RunID)
	if err != nil {
		return ctx, fmt.Errorf("resolve run directory: %w", err)
	}
	identity, exists, err := gaterun.ReadIdentity(runDir)
	if err != nil {
		return ctx, fmt.Errorf("read run identity for %s: %w", req.RunID, err)
	}
	if exists {
		return replayResearchContext(ctx, req, sel, identity)
	}
	_, accepted, err := gaterun.ReadResult(runDir)
	if err != nil {
		return ctx, fmt.Errorf("read accepted result for %s: %w", req.RunID, err)
	}
	if accepted {
		// The coordinator checks durable provenance under the run lock.
		// A missing identity cannot authorize creating a checkout marker.
		if sel.Gated && req.WorkingDir != "" {
			return ctx, fmt.Errorf("run %s has a durable result but no durable identity binding", req.RunID)
		}
		return ctx, nil
	}
	return freshResearchContext(ctx, req, sel)
}

// freshResearchContext binds a run that has no identity yet.
func freshResearchContext(ctx context.Context, req GateIngestRequest, sel ResearchSelection) (context.Context, error) {
	binding := sel.Binding
	if binding == nil && sel.Gated && req.WorkingDir != "" {
		var err error
		if binding, err = bindResearchDir(ctx, req.ProjectRoot, req.WorkingDir); err != nil {
			return ctx, err
		}
	}
	if binding == nil {
		return ctx, nil
	}
	return checkout.WithBinding(ctx, binding), nil
}

// replayResearchContext uses the persisted binding and never binds anew.
func replayResearchContext(ctx context.Context, req GateIngestRequest, sel ResearchSelection, identity *gaterun.RunIdentity) (context.Context, error) {
	stored, err := checkout.Decode(identity.EvidenceRoot)
	if err != nil {
		return ctx, fmt.Errorf("run %s identity is unusable: %w", req.RunID, err)
	}
	if err := verifyReplaySelection(ctx, req, sel, stored); err != nil {
		return ctx, err
	}
	return checkout.WithBinding(ctx, stored), nil
}

// verifyReplaySelection validates an explicit selection without creating a marker.
func verifyReplaySelection(ctx context.Context, req GateIngestRequest, sel ResearchSelection, stored *checkout.Binding) error {
	if sel.Binding != nil {
		if stored == nil || *sel.Binding != *stored {
			return fmt.Errorf("selected checkout conflicts with the checkout run %s is bound to", req.RunID)
		}
		return nil
	}
	if req.WorkingDir == "" || (!sel.Gated && stored == nil) {
		return nil
	}
	return verifyRequestedReplayDir(ctx, req, stored)
}

func verifyRequestedReplayDir(ctx context.Context, req GateIngestRequest, stored *checkout.Binding) error {
	project, isParent, err := resolveResearchDir(ctx, req.ProjectRoot, req.WorkingDir)
	if err != nil {
		return err
	}
	if stored == nil {
		if isParent {
			return nil
		}
		return fmt.Errorf("run %s is bound to the parent project; a selected checkout cannot be attached to it", req.RunID)
	}
	if isParent || project != stored.Root {
		return fmt.Errorf("selected checkout conflicts with the checkout run %s is bound to", req.RunID)
	}
	handle, err := stored.Open(ctx)
	if err != nil {
		return fmt.Errorf("explicit checkout conflicts with run %s: %w", req.RunID, err)
	}
	return handle.Close()
}

// bindResearchDir resolves and binds a selected directory of a fresh run.
func bindResearchDir(ctx context.Context, parentProject, workingDir string) (*checkout.Binding, error) {
	_, binding, _, err := selectResearchCheckout(ctx, parentProject, workingDir)
	return binding, err
}

func selectResearchCheckout(ctx context.Context, parentProject, workingDir string) (string, *checkout.Binding, bool, error) {
	selected, err := os.OpenRoot(workingDir)
	if err != nil {
		return "", nil, false, fmt.Errorf("find candidate repository: %w", err)
	}
	defer func() { _ = selected.Close() }()
	identity, err := selected.Stat(".")
	if err != nil {
		return "", nil, false, err
	}
	project, isParent, err := resolveResearchDir(ctx, parentProject, workingDir)
	if err != nil {
		return "", nil, false, err
	}
	if isParent {
		current, err := os.Stat(project)
		if err != nil || !os.SameFile(identity, current) {
			return "", nil, false, fmt.Errorf("selected research project changed during eligibility")
		}
		return project, nil, true, nil
	}
	binding, err := checkout.BindMatching(ctx, project, identity)
	if err != nil {
		return "", nil, false, fmt.Errorf("bind research checkout %q: %w", project, err)
	}
	return project, &binding, false, nil
}

func resolveResearchDir(ctx context.Context, parentProject, workingDir string) (string, bool, error) {
	if err := ValidateBugWorkingDir(ctx, parentProject, workingDir); err != nil {
		return "", false, fmt.Errorf("research working directory: %w", err)
	}
	project, err := BugWorktreeProjectRoot(ctx, parentProject, workingDir)
	if err != nil {
		return "", false, fmt.Errorf("research working directory: %w", err)
	}
	parent, err := canonicalBugProject(parentProject)
	if err != nil {
		return "", false, fmt.Errorf("resolve parent project: %w", err)
	}
	return project, project == parent, nil
}
