package runner

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/trackerattempts"
)

// trackerAttemptEnv prepares the run's ledger and returns the environment that
// points the host's shark invocations at it. The ledger is created empty so an
// absent file later means tampering, not "no attempts".
func trackerAttemptEnv(projectRoot, runID string) ([]string, error) {
	runDir, err := gaterun.RunDir(projectRoot, runID)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(runDir, trackerattempts.LedgerName)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("tracker attempt ledger already exists or cannot be created: %w", err)
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	return []string{trackerattempts.EnvLog + "=" + path, trackerattempts.EnvRun + "=" + runID}, nil
}
