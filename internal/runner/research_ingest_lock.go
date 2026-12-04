package runner

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
)

// Keep the registration locked from fresh verification through acceptance.
func ingestResearchUnderCheckoutLock(ctx context.Context, req GateIngestRequest, binding checkout.Binding, prepare func() ([]byte, error)) (*GateIngestResult, error) {
	registration, err := gaterun.LockCheckoutRuns(ctx, req.ProjectRoot, binding)
	if err != nil {
		return nil, fmt.Errorf("lock research checkout: %w", err)
	}
	defer func() {
		if err := registration.Close(); err != nil {
			slog.Warn("release research checkout lock", "run_id", req.RunID, "error", err)
		}
	}()
	if err := checkFreshResearchBinding(ctx, req, binding); err != nil {
		return nil, err
	}
	if err := prepareResearchEnvelope(&req, prepare); err != nil {
		return nil, err
	}
	if err := registration.Track(req.RunID); err != nil {
		return nil, fmt.Errorf("record research checkout dependency for %s: %w", req.RunID, err)
	}
	return IngestGateResult(ctx, req)
}

func checkFreshResearchBinding(ctx context.Context, req GateIngestRequest, binding checkout.Binding) error {
	dir, err := gaterun.RunDir(req.ProjectRoot, req.RunID)
	if err != nil {
		return err
	}
	_, accepted, err := gaterun.ReadResult(dir)
	if err != nil || accepted {
		return err // Accepted operations use their saved identity and replay rules.
	}
	handle, err := binding.Open(ctx)
	if err != nil {
		return fmt.Errorf("selected checkout is not usable: %w", err)
	}
	return handle.Close()
}
