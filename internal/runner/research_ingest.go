package runner

import (
	"context"
	"fmt"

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
	bound, err := researchIngestContext(ctx, req, sel)
	if err != nil {
		return nil, fmt.Errorf("gate ingestion: %w", err)
	}
	return IngestGateResult(bound, req)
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
	// A fresh binding must be usable before any result becomes recoverable.
	handle, err := binding.Open(ctx)
	if err != nil {
		return ctx, fmt.Errorf("selected checkout is not usable: %w", err)
	}
	_ = handle.Close() // Verification only.
	return checkout.WithBinding(ctx, binding), nil
}

// replayResearchContext uses the persisted binding and never binds anew.
func replayResearchContext(ctx context.Context, req GateIngestRequest, sel ResearchSelection, identity *gaterun.RunIdentity) (context.Context, error) {
	stored, err := checkout.Decode(identity.EvidenceRoot)
	if err != nil {
		return ctx, fmt.Errorf("run %s identity is unusable: %w", req.RunID, err)
	}
	selected := sel.Binding
	if selected == nil && sel.Gated && req.WorkingDir != "" {
		if selected, err = bindResearchDir(ctx, req.ProjectRoot, req.WorkingDir); err != nil {
			return ctx, err
		}
	}
	switch {
	case selected != nil && stored == nil:
		return ctx, fmt.Errorf("run %s is bound to the parent project; a selected checkout cannot be attached to it", req.RunID)
	case selected != nil && *selected != *stored:
		return ctx, fmt.Errorf("selected checkout conflicts with the checkout run %s is bound to", req.RunID)
	}
	return checkout.WithBinding(ctx, stored), nil
}

// bindResearchDir resolves and binds a selected directory of a fresh run. A
// directory that is the parent project itself selects nothing.
func bindResearchDir(ctx context.Context, parentProject, workingDir string) (*checkout.Binding, error) {
	if err := ValidateBugWorkingDir(ctx, parentProject, workingDir); err != nil {
		return nil, fmt.Errorf("research working directory: %w", err)
	}
	project, err := BugWorktreeProjectRoot(ctx, parentProject, workingDir)
	if err != nil {
		return nil, fmt.Errorf("research working directory: %w", err)
	}
	parent, err := canonicalBugProject(parentProject)
	if err != nil {
		return nil, fmt.Errorf("resolve parent project: %w", err)
	}
	if project == parent {
		return nil, nil
	}
	binding, err := checkout.Bind(ctx, project)
	if err != nil {
		return nil, fmt.Errorf("bind research checkout %q: %w", project, err)
	}
	return &binding, nil
}
