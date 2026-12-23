//go:build linux

package contracts

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

// This opt-in debugger test pauses a source-built CLI after its task read.
// GDB and permission to trace a child process are needed; normal CI exercises
// the portable service and command projection tests instead.
func TestB115MetadataCLITransitionInterleaving(t *testing.T) {
	if os.Getenv("B115_GDB_INTERLEAVING") != "1" {
		t.Skip("set B115_GDB_INTERLEAVING=1 to run GDB CLI interleavings")
	}
	if _, err := exec.LookPath("gdb"); err != nil {
		t.Skip("gdb is unavailable")
	}
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	c.success(t, "task", "create", "E01", "F01", "Prerequisite")
	c.success(t, "task", "create", "E01", "F01", "Dependent", "--depends-on", "T-E01-F01-001")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, unified := range []bool{false, true} {
		for _, variant := range []string{"normal", "parallel", "clear"} {
			for _, release := range []bool{false, true} {
				t.Run(fmt.Sprintf("unified=%t/%s/release=%t", unified, variant, release), func(t *testing.T) { b115CLIRace(t, c, db, unified, variant, release) })
			}
		}
	}
}

func b115CLIRace(t *testing.T, c b119CLI, db *sql.DB, unified bool, variant string, release bool) {
	t.Helper()
	// Reset fixture to a completed prerequisite and an active dependent.
	_, err := db.Exec(`UPDATE tasks SET status=CASE key WHEN 'T-E01-F01-001' THEN 'completed' ELSE 'development' END, blocked_reason=NULL, blocked_at=NULL, depends_on=CASE key WHEN 'T-E01-F01-002' THEN '["T-E01-F01-001"]' ELSE NULL END`)
	require.NoError(t, err)
	if release {
		c.success(t, "status", "set", "T-E01-F01-001", "development", "--force", "--reason=fixture")
	}
	resume, done, output, cancel := b115PauseMetadataCLI(t, c, unified, variant)
	defer cancel()
	defer func() { _ = os.WriteFile(resume, nil, 0600) }()
	target := "development"
	if release {
		target = "completed"
	}
	c.success(t, "status", "set", "T-E01-F01-001", target, "--force", "--reason=interleaving")
	before := b115ReadMetadataSnapshot(t, db)
	require.Equal(t, !release, before.reason.Valid)
	require.Equal(t, !release, before.blockedAt.Valid)
	if release {
		require.Equal(t, "draft", before.status)
	} else {
		require.Equal(t, "blocked", before.status)
		require.Equal(t, "Prerequisite task T-E01-F01-001 was reopened", before.reason.String)
	}
	require.NoError(t, os.WriteFile(resume, nil, 0600))
	require.NoError(t, <-done, output.String())
	b115AssertCLIRace(t, db, before, output.String())
}

func b115AwaitCLIBreakpoint(t *testing.T, ctx context.Context, hit string, done <-chan error, output *bytes.Buffer) {
	t.Helper()
	for {
		if _, err := os.Stat(hit); err == nil {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("debugger exited before breakpoint: %v\n%s", err, output.String())
		case <-ctx.Done():
			t.Fatal("breakpoint timeout")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func b115PauseMetadataCLI(t *testing.T, c b119CLI, unified bool, variant string) (string, <-chan error, *bytes.Buffer, context.CancelFunc) {
	t.Helper()
	dir := t.TempDir()
	hit := filepath.Join(dir, "hit")
	resume := filepath.Join(dir, "resume")
	source := filepath.Join(projectRootTC011(t), "internal/repository/task/repository_task_metadata_update.go")
	script := fmt.Sprintf("set pagination off\nset confirm off\nbreak %s:19\ncommands\nsilent\nshell touch %s\nshell while [ ! -f %s ]; do sleep 0.02; done\ncontinue\nend\nrun\n", source, hit, resume)
	scriptPath := filepath.Join(dir, "race.gdb")
	require.NoError(t, os.WriteFile(scriptPath, []byte(script), 0600))
	args := []string{"--db", c.dbPath, "--json", "task", "update", "T-E01-F01-002", "--title=updated title"}
	if unified {
		args = []string{"--db", c.dbPath, "--json", "update", "T-E01-F01-002", "--title=updated title"}
	}
	if variant == "parallel" {
		args = append(args, "--parallel")
	} else if variant == "clear" {
		args = append(args, "--depends-on=")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)

	cmd := exec.CommandContext(ctx, "gdb", append([]string{"-q", "-batch", "-x", scriptPath, "--args", c.binary}, args...)...)
	cmd.Dir = c.dir
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	require.NoError(t, cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	b115AwaitCLIBreakpoint(t, ctx, hit, done, &output)
	return resume, done, &output, cancel

}

type b115MetadataSnapshot struct {
	title, status              string
	reason                     sql.NullString
	blockedAt                  sql.NullTime
	taskHistory, entityHistory int
	progress                   float64
}

func b115ReadMetadataSnapshot(t *testing.T, db *sql.DB) b115MetadataSnapshot {
	t.Helper()
	var s b115MetadataSnapshot
	require.NoError(t, db.QueryRow(`SELECT title,status,blocked_reason,blocked_at FROM tasks WHERE key='T-E01-F01-002'`).Scan(&s.title, &s.status, &s.reason, &s.blockedAt))
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM task_history`).Scan(&s.taskHistory))
	require.Zero(t, s.taskHistory)
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM entity_history`).Scan(&s.entityHistory))
	require.NoError(t, db.QueryRow(`SELECT progress_pct FROM features WHERE key='E01-F01'`).Scan(&s.progress))
	return s
}
func b115AssertCLIRace(t *testing.T, db *sql.DB, before b115MetadataSnapshot, text string) {
	t.Helper()
	pos := strings.Index(text, "{\n")
	require.NotEqual(t, -1, pos, text)
	var result models.Task
	require.NoError(t, json.NewDecoder(strings.NewReader(text[pos:])).Decode(&result), text)
	require.Equal(t, "updated title", result.Title)
	require.Equal(t, models.TaskStatus(before.status), result.Status)
	require.Equal(t, before.reason.Valid, result.BlockedReason != nil)
	if before.reason.Valid {
		require.Equal(t, before.reason.String, *result.BlockedReason)
	}
	require.Equal(t, before.blockedAt, result.BlockedAt)
	after := b115ReadMetadataSnapshot(t, db)
	require.Equal(t, "updated title", after.title)
	before.title = after.title
	require.Equal(t, before, after)
}
