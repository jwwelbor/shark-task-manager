package commands

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

func TestRunExplicitConfigOutsideProjectRecordsFailedLifecycle(t *testing.T) {
	configDir := t.TempDir()
	configPath := filepath.Join(configDir, "outside-project.json")
	require.NoError(t, os.WriteFile(configPath, []byte(`{"observability":{"enabled":true}}`), 0o600))
	projectlessDir := t.TempDir()
	previousDir, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(projectlessDir))
	t.Cleanup(func() { require.NoError(t, os.Chdir(previousDir)) })
	var explicitConfig string
	cmd := &cobra.Command{Use: "run <entity-key>", Args: cobra.ExactArgs(1)}
	cmd.Flags().StringVar(&explicitConfig, "config", "", "config path")
	cmd.Flags().String("harness", "", "harness")
	cmd.Flags().String("harness-version", "", "harness version")
	cmd.Flags().String("harness-model", "", "harness model")
	createInvocation := func(cmd *cobra.Command, args []string) *runInvocation {
		return newRunInvocationWithDependencies(cmd, args, func() (*config.Config, error) {
			return config.NewManager(explicitConfig).Load()
		}, cli.FindProjectRoot, false)
	}
	cmd.SetContext(context.WithValue(context.Background(), runInvocationFactoryContextKey{}, createInvocation))
	cmd.RunE = runRun
	cmd.SetArgs([]string{"--config", configPath, "E07-F01-001"})
	var runErr error
	lines := captureLog(func() { runErr = cmd.Execute() })
	require.Equal(t, configPath, explicitConfig, "the fresh command must parse --config")
	require.ErrorContains(t, runErr, "task not found")
	events := parseLogLines(t, lines)
	require.Len(t, events, 2)
	start, end := requireLifecycleEvents(t, events)
	require.NotNil(t, start)
	require.NotNil(t, end)
	assertLifecycleOrder(t, events)
	runID, ok := start["run_id"].(string)
	require.True(t, ok)
	assertLifecycleRunIDs(t, start, end, runID)
	require.Equal(t, "failed", end["outcome"])
	require.Equal(t, "run did not complete", end["error"])
}

type recordingCreator struct {
	removeErr error
	removed   []string
}

func (c *recordingCreator) CreateWorktree(context.Context, string, string, string) error { return nil }
func (c *recordingCreator) RemoveWorktree(_ context.Context, path string) error {
	c.removed = append(c.removed, path)
	return c.removeErr
}

// Teardown must see the result and lease that exist when it runs, not the
// nil values present when it was deferred. A run that sets its result after
// registering teardown would otherwise release as "failed" and log
// "unknown".
func TestRunInvocationTeardownReadsFinalState(t *testing.T) {
	root := t.TempDir()
	mock := &mockRunClaimService{}
	s := &runInvocation{runID: "run-td-1", key: "E01-F01-001"}
	s.rec = runner.NewLivenessRecorder(root, s.runID, s.key, false, s.start)
	s.lease = &activeRunLease{svc: mock, entityType: "task", entityKey: s.key, sessionID: "sid"}

	// Set AFTER the recorder and lease exist, as launch does.
	s.result = &runner.RunResult{EntityKey: s.key, Outcome: "completed", FinalStatus: "done"}
	s.teardown(context.Background(), &bytes.Buffer{})

	if len(mock.releases) != 1 || mock.releases[0].outcome != "completed" {
		t.Fatalf("lease released with %+v, want outcome completed", mock.releases)
	}
	log, err := os.ReadFile(filepath.Join(root, ".shark", "runs", s.runID, "run.log"))
	if err != nil {
		t.Fatalf("run.log: %v", err)
	}
	if !strings.Contains(string(log), "outcome=completed") {
		t.Fatalf("run.log must record the final outcome, got %q", log)
	}
}

func TestRunInvocationTeardownWithoutResultReportsFailure(t *testing.T) {
	mock := &mockRunClaimService{}
	s := &runInvocation{runID: "run-td-2", key: "E01-F01-001"}
	s.lease = &activeRunLease{svc: mock, entityType: "task", entityKey: s.key, sessionID: "sid"}
	s.teardown(context.Background(), &bytes.Buffer{})
	if len(mock.releases) != 1 || mock.releases[0].outcome != "failed" {
		t.Fatalf("a run that never produced a result must release as failed, got %+v", mock.releases)
	}
}

// A recorder started in begin() leaves a log even when the run stops before
// any controller work, which is what lets a Question-paused run be diagnosed.
func TestRunInvocationBeginLeavesLogForEarlyStop(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".sharkconfig.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	s := &runInvocation{runID: "run-begin-1", key: "E01-F01-001", entityType: "task"}
	if err := s.begin(); err != nil {
		t.Fatalf("begin: %v", err)
	}
	s.teardown(context.Background(), &bytes.Buffer{})
	if s.rec == nil {
		t.Fatal("begin must create the recorder")
	}
	if _, err := os.Stat(filepath.Join(root, ".shark", "runs", s.runID, "run.log")); err != nil {
		t.Fatalf("an early stop after begin must still leave run.log: %v", err)
	}
}

// Cleanup warnings go to the supplied writer (stderr in production), never
// stdout, so `shark run --json` output stays machine readable.
func TestRunCheckoutCleanupWarnsOnWriterNotStdout(t *testing.T) {
	creator := &recordingCreator{removeErr: errors.New("busy")}
	var warn bytes.Buffer
	project := t.TempDir()
	wt := bindWorktree(t, project, "cleanup-warning")
	binding, err := checkout.Bind(context.Background(), wt)
	require.NoError(t, err)
	c := &runCheckout{creator: creator, path: wt, entityType: "task", binding: binding}
	require.NoError(t, c.publishOwner(context.Background(), project))
	c.cleanup(&warn, project, nil)
	if len(creator.removed) != 1 || !strings.Contains(warn.String(), "warning: failed to remove worktree "+wt+": busy") {
		t.Fatalf("removed=%v warn=%q", creator.removed, warn.String())
	}
}

func TestRunCheckoutCleanupWarnsWhenOwnerIsMissingButCheckoutRemains(t *testing.T) {
	creator := &recordingCreator{}
	var warn bytes.Buffer
	project := t.TempDir()
	wt := bindWorktree(t, project, "missing-owner")
	binding, err := checkout.Bind(context.Background(), wt)
	require.NoError(t, err)
	c := &runCheckout{creator: creator, path: wt, entityType: "task", binding: binding}
	require.NoError(t, c.publishOwner(context.Background(), project))
	require.NoError(t, c.active.Close())
	c.active = nil

	journal, err := gaterun.LockCheckoutRuns(context.Background(), project, binding)
	require.NoError(t, err)
	require.NoError(t, journal.ClearOwner())
	require.NoError(t, journal.Close())

	c.cleanup(&warn, project, nil)
	require.Empty(t, creator.removed)
	require.Contains(t, warn.String(), "owner record is missing while the checkout still exists")
}

func TestRunCheckoutBugWorktreeIsRetained(t *testing.T) {
	creator := &recordingCreator{}
	var warn bytes.Buffer
	(&runCheckout{creator: creator, path: "/wt/b", entityType: "bug"}).cleanup(&warn, "", nil)
	if len(creator.removed) != 0 || !strings.Contains(warn.String(), "retained") {
		t.Fatalf("bug worktree must be retained: removed=%v warn=%q", creator.removed, warn.String())
	}
	var none *runCheckout
	none.cleanup(&warn, "", nil) // nil checkout is a no-op
}

// Every controller, top-level or cascade child, must receive gate ingestion
// and a harness resolver; omitting either silently breaks gate_result_v1
// steps or harness resolution partway down a cascade.
func TestRunInvocationControllerDepsWireGateIngestAndResolver(t *testing.T) {
	s := &runInvocation{}
	s.wiring.gateIngest = &runner.GateIngestDeps{}
	for _, typ := range []string{"epic", "task"} {
		deps := s.controllerDeps(typ, nil, nil, nil)
		if deps.GateIngest != s.wiring.gateIngest {
			t.Errorf("%s: GateIngest not wired", typ)
		}
		if deps.HarnessResolver == nil || deps.RunChild == nil || deps.PromptAssembler == nil {
			t.Errorf("%s: resolver/runChild/assembler missing: %+v", typ, deps)
		}
	}
}

func TestRunInvocationRunOptionsCarryHarnessOverrideAndLease(t *testing.T) {
	s := &runInvocation{runID: "r", entityType: "task",
		harness: services.HarnessIdentity{Type: "codex"}}
	s.rec = runner.NewLivenessRecorder("", "r", "k", false, s.start)
	s.lease = &activeRunLease{sessionID: "sid"}
	opts, _ := s.runOptions(context.Background(), "/p", "/w")
	if opts.HarnessOverride.Type != "codex" || opts.SessionID != "sid" || opts.WorkingDir != "/w" || opts.Progress == nil {
		t.Fatalf("run options lost wiring: %+v", opts)
	}
}
