package contracts

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// B154: a check_or_resume step must save its gate result, which needs a lease.
func TestB154CheckOrResumeSavesTheGateResult(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture worker uses a POSIX shell")
	}
	binary := buildB106ContractShark(t)
	project := t.TempDir()
	initCC044Baseline(t, project)
	db := filepath.Join(project, "fixture.db")
	shark := b106ContractShark(t, binary, project, db)
	shark("admin", "init", "--non-interactive")
	shark("create", "tech-debt", "Resume fixture")
	shark("status", "set", "TD-001", "in_progress", "--force", "--reason", "setup")
	pass := `{"kind":"final","recommended_outcome":"pass","evidence":[],"gate_result":{"schema_version":1,"summary":"resolved"}}`
	fake := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' '%s'\n", claudeEnvelope(t, pass))
	require.NoError(t, os.WriteFile(filepath.Join(fake, "claude"), []byte(script), 0700))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "run", "TD-001", "--once", "--db", db, "--json")
	cmd.Dir = project
	cmd.Env = append(os.Environ(), "PATH="+fake+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.Output()
	require.NoError(t, err)
	var result struct {
		FinalStatus string `json:"final_status"`
		Error       string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(out, &result), string(out))
	require.Equal(t, "resolved", result.FinalStatus, result.Error)
}
