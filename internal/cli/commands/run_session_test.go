package commands

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

func TestRunExplicitConfigOutsideProjectRecordsFailedLifecycle(t *testing.T) {
	configDir := t.TempDir()
	configPath := filepath.Join(configDir, "outside-project.json")
	require.NoError(t, os.WriteFile(configPath, []byte(`{"observability":{"enabled":true}}`), 0o600))
	projectlessDir := t.TempDir()
	packageDir, err := os.Getwd()
	require.NoError(t, err)
	repoRoot, err := filepath.Abs(filepath.Join(packageDir, "..", "..", ".."))
	require.NoError(t, err)
	binary := filepath.Join(t.TempDir(), "shark")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.Command("go", "build", "-buildvcs=false", "-o", binary, "./cmd/shark")
	build.Dir = repoRoot
	buildOutput, err := build.CombinedOutput()
	require.NoError(t, err, string(buildOutput))
	cmd := exec.Command(binary, "--config", configPath, "--db", filepath.Join(configDir, "cli.db"), "run", "E07-F01-001")
	cmd.Dir = projectlessDir
	output, err := cmd.CombinedOutput()
	require.Error(t, err, string(output))
	require.Contains(t, string(output), "task not found")
	runDir := filepath.Join(projectlessDir, ".shark", "runs")
	runEntries, err := os.ReadDir(runDir)
	require.NoError(t, err)
	require.Len(t, runEntries, 1)
	_, err = os.Stat(filepath.Join(runDir, runEntries[0].Name(), "run.log"))
	require.NoError(t, err)
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "{") {
			lines = append(lines, line)
		}
	}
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
	require.Equal(t, 0, opts.MaxDispatches)

	prevOnce := runOnce
	t.Cleanup(func() { runOnce = prevOnce })
	runOnce = true
	onceOpts, _ := s.runOptions(context.Background(), "/p", "/w")
	require.Equal(t, 1, onceOpts.MaxDispatches)
}

func TestRunCmdHasOnceFlag(t *testing.T) {
	flag := runCmd.Flags().Lookup("once")
	require.NotNil(t, flag, "runCmd must register --once flag")
	require.Equal(t, "false", flag.DefValue)
}

type cliOnceTransitioner struct {
	status string
	edges  map[string]string
}

func (c *cliOnceTransitioner) TransitionStatus(_ context.Context, _ string, target string, _ services.TransitionOptions) (*services.TransitionResult, error) {
	c.status = target
	return &services.TransitionResult{ToStatus: target}, nil
}

func (c *cliOnceTransitioner) GetNextStatus(_ context.Context, key string) (*services.NextStatusInfo, error) {
	info := &services.NextStatusInfo{EntityKey: key, CurrentStatus: c.status}
	if next, ok := c.edges[c.status]; ok {
		info.AvailableTransitions = []services.TransitionInfoWithAction{{TransitionInfo: workflow.TransitionInfo{TargetStatus: next}}}
		info.Outcomes = map[string]string{"pass": next}
	}
	return info, nil
}

type cliOnceDispatcher struct {
	dispatched int
}

func (d *cliOnceDispatcher) Name() string { return "mock-anthropic" }
func (d *cliOnceDispatcher) BuildCommand(input runner.DispatchInput) (string, error) {
	return "mock " + input.EntityKey, nil
}
func (d *cliOnceDispatcher) Dispatch(_ context.Context, _ runner.DispatchInput) (*runner.DispatchResult, error) {
	d.dispatched++
	return &runner.DispatchResult{ExitCode: 0, Stdout: "RECOMMENDED OUTCOME: pass"}, nil
}

func newOnceCLIInvocation(root string, mockClaims *mockRunClaimService, dispatcher runner.AgentDispatcher) *runInvocation {
	transitioner := &cliOnceTransitioner{
		status: "todo",
		edges: map[string]string{
			"todo":             "in_development",
			"in_development":   "ready_for_review",
			"ready_for_review": "completed",
		},
	}
	actions := &config.MockActionService{
		GetStatusActionFunc: func(_ context.Context, status string) (*config.OrchestratorAction, error) {
			if status == "todo" {
				return &config.OrchestratorAction{Action: config.ActionAdvanceStatus}, nil
			}
			return &config.OrchestratorAction{Action: config.ActionSpawnAgent, Provider: "anthropic"}, nil
		},
		GetStatusActionPopulatedFunc: func(_ context.Context, status string, _ map[string]string) (*config.PopulatedAction, error) {
			if status == "todo" {
				return &config.PopulatedAction{Action: config.ActionAdvanceStatus}, nil
			}
			return &config.PopulatedAction{Action: config.ActionSpawnAgent, Provider: "anthropic", AgentType: "developer", Instruction: "work"}, nil
		},
	}
	s := &runInvocation{
		runID:      "run-once-cli",
		entityType: "task",
		key:        "E01-F01-001",
		project:    root,
		wiring: runWiring{
			transitioner: transitioner,
			actionSvc:    actions,
			workflowSvc:  workflow.NewService(""),
			dispatchers:  map[string]runner.AgentDispatcher{"anthropic": dispatcher},
		},
	}
	s.rec = runner.NewLivenessRecorder(root, s.runID, s.key, false, s.start)
	s.lease = &activeRunLease{svc: mockClaims, entityType: "task", entityKey: s.key, sessionID: "sid-once"}
	return s
}

func TestRunInvocationOnceLaunchAndTeardownReleaseLeaseCleanly(t *testing.T) {
	prevOnce, prevWorktree, prevWorkDir, prevDryRun := runOnce, runWorktree, runWorkDir, runDryRun
	t.Cleanup(func() {
		runOnce, runWorktree, runWorkDir, runDryRun = prevOnce, prevWorktree, prevWorkDir, prevDryRun
	})
	runOnce, runWorktree, runWorkDir, runDryRun = true, false, "", false

	mockClaims := &mockRunClaimService{}
	dispatcher := &cliOnceDispatcher{}
	s := newOnceCLIInvocation(t.TempDir(), mockClaims, dispatcher)

	require.NoError(t, s.launch(context.Background()))
	s.teardown(context.Background(), &bytes.Buffer{})

	require.Equal(t, 1, dispatcher.dispatched)
	require.NotNil(t, s.result)
	require.Equal(t, "completed", s.result.Outcome)
	require.Equal(t, "ready_for_review", s.result.FinalStatus)
	require.Len(t, mockClaims.releases, 1)
	require.Equal(t, runReleaseCall{entityType: "task", entityKey: "E01-F01-001", sessionID: "sid-once", outcome: "completed"}, mockClaims.releases[0])
}
