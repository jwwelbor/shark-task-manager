package contracts

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

func e40I03RunSourceFiles(t *testing.T, commandsDir string) []string {
	t.Helper()
	entries, err := os.ReadDir(commandsDir)
	if err != nil {
		t.Fatalf("read run command directory: %v", err)
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && strings.HasPrefix(name, "run") && strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			names = append(names, name)
		}
	}
	return names
}

// e40I03Stderr holds the pipe swap's state; the swap itself is in
// TestTC001_I03LivenessContract.
type e40I03Stderr struct {
	orig, pw, pr *os.File
	mu           *sync.Mutex
	buf          *strings.Builder
	done         chan struct{}
}

func (c *e40I03Stderr) write(p []byte) {
	c.mu.Lock()
	c.buf.Write(p)
	c.mu.Unlock()
}

func (c *e40I03Stderr) restore() {
	os.Stderr = c.orig
	_ = c.pw.Close()
	<-c.done
	_ = c.pr.Close()
}

// restoreIfActive is the belt-and-braces deferred form: if a t.Fatalf exits
// early, still put stderr back for any later test in the same binary.
func (c *e40I03Stderr) restoreIfActive() {
	if os.Stderr == c.pw {
		c.restore()
	}
}

func (c *e40I03Stderr) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}

// e40I03StartLiveRun starts the recorder and a run whose dispatch blocks
// until the returned channel is closed, and waits for the dispatch stage to
// open.
func e40I03StartLiveRun(t *testing.T, root, runID, entityKey string) (*runner.LivenessRecorder, chan struct{}, <-chan e40I03RunOutcome) {
	t.Helper()
	rec := runner.NewLivenessRecorder(root, runID, entityKey, true /* jsonMode */, time.Now())
	rec.Start()
	// Stop() is idempotent, so this is safe alongside the explicit call on the
	// success path; it keeps a t.Fatal from leaking the ticker goroutine.
	t.Cleanup(rec.Stop)

	dispatchEntered := make(chan struct{})
	proceed := make(chan struct{})
	controller := e40I03NewController(t, dispatchEntered, proceed)
	runDone := e40I03StartRun(controller, rec, root, runID, entityKey)
	select {
	case <-dispatchEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the controller to open the dispatch stage")
	}
	return rec, proceed, runDone
}

// e40I03NewController builds a single-stage controller whose dispatch blocks
// until proceed is closed, signalling entry on dispatchEntered.
func e40I03NewController(t *testing.T, dispatchEntered, proceed chan struct{}) *runner.RunController {
	t.Helper()
	dispatcher := &e40I03StubDispatcher{
		dispatchFunc: func(ctx context.Context, input runner.DispatchInput) (*runner.DispatchResult, error) {
			close(dispatchEntered)
			<-proceed
			return &runner.DispatchResult{ExitCode: 0, Duration: time.Millisecond}, nil
		},
	}
	calls := 0
	transitioner := &e40I03StubTransitioner{
		getNextStatusFunc: func(ctx context.Context, key string) (*services.NextStatusInfo, error) {
			calls++
			if calls == 1 {
				// Pre-loop status read: not terminal, so the loop proceeds.
				return &services.NextStatusInfo{CurrentStatus: "in_development"}, nil
			}
			// Post-dispatch read: zero transitions with a changed status ends
			// the run as "completed" without a second dispatch.
			return &services.NextStatusInfo{CurrentStatus: "completed"}, nil
		},
	}
	actionSvc := &config.MockActionService{
		GetStatusActionPopulatedFunc: func(ctx context.Context, status string, vars map[string]string) (*config.PopulatedAction, error) {
			return &config.PopulatedAction{Action: config.ActionSpawnAgent, AgentType: "developer", Provider: "anthropic", Instruction: "do the work"}, nil
		},
	}
	controller, err := runner.NewRunController(runner.RunControllerDeps{
		Transitioner: transitioner,
		ActionSvc:    actionSvc,
		WorkflowSvc:  workflow.NewService(""),
		Dispatchers:  map[string]runner.AgentDispatcher{"anthropic": dispatcher},
	})
	if err != nil {
		t.Fatalf("NewRunController: %v", err)
	}
	return controller
}

type e40I03RunOutcome struct {
	result *runner.RunResult
	err    error
}

func e40I03StartRun(c *runner.RunController, rec *runner.LivenessRecorder, root, runID, key string) <-chan e40I03RunOutcome {
	done := make(chan e40I03RunOutcome, 1)
	go func() {
		result, err := c.Run(context.Background(), key, runner.RunOptions{Progress: rec.Observe, ProjectRoot: root, RunID: runID})
		done <- e40I03RunOutcome{result, err}
	}()
	return done
}

func e40I03AwaitRun(t *testing.T, done <-chan e40I03RunOutcome) *runner.RunResult {
	t.Helper()
	select {
	case out := <-done:
		if out.err != nil {
			t.Fatalf("controller.Run() error = %v", out.err)
		}
		return out.result
	case <-time.After(10 * time.Second):
		t.Fatal("controller.Run did not return after the dispatch was unblocked")
	}
	return nil
}

// e40I03RequireOpenStageLine finds the last run.log line carrying marker
// (polling for it when poll is set) and pins the stage fields to that line
// itself, so the check cannot pass vacuously on a different line's tokens.
func e40I03RequireOpenStageLine(t *testing.T, logPath, marker, entityKey string, poll bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	var line string
	for {
		line = e40I03LastLineContaining(e40I03MustReadFile(t, logPath), marker)
		if line != "" || !poll || time.Now().After(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if line == "" {
		t.Fatalf("run.log (pre-close) has no %q line; got:\n%s", strings.TrimSpace(marker), e40I03MustReadFile(t, logPath))
	}
	for _, want := range []string{entityKey, "status=in_development", "agent=developer", "provider=anthropic"} {
		if !strings.Contains(line, want) {
			t.Errorf("run.log %s line missing %q: %q", strings.TrimSpace(marker), want, line)
		}
	}
}

// e40I03CheckNDJSON asserts every stderr line is NDJSON with D3's required
// keys, skipping Start()'s plain-text path announcement.
func e40I03CheckNDJSON(t *testing.T, stderrOut string) {
	t.Helper()
	sawEvents := map[string]bool{}
	for _, line := range strings.Split(strings.TrimRight(stderrOut, "\n"), "\n") {
		if line == "" || strings.HasPrefix(line, "run.log: ") {
			continue
		}
		if event := e40I03CheckNDJSONLine(t, line); event != "" {
			sawEvents[event] = true
		}
	}
	for _, want := range []string{"stage_start", "heartbeat", "stage_end"} {
		if !sawEvents[want] {
			t.Errorf("stderr never emitted a %q event across the whole run", want)
		}
	}
}

// e40I03CheckNDJSONLine validates one line and returns its event name.
func e40I03CheckNDJSONLine(t *testing.T, line string) string {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(line), &fields); err != nil {
		t.Fatalf("stderr line failed to parse as JSON (I-03 consumer-rule violation for a non-plain-text line): %q: %v", line, err)
	}
	for _, key := range e40I03NDJSONRequiredKeys {
		if _, ok := fields[key]; !ok {
			t.Errorf("NDJSON line missing required key %q: %s", key, line)
		}
	}
	if _, ok := fields["phase"]; ok {
		t.Errorf("NDJSON line unexpectedly carries a phase key (D3: phase is deliberately absent): %s", line)
	}
	var event string
	_ = json.Unmarshal(fields["event"], &event)
	switch event {
	case "stage_start", "heartbeat", "stage_end":
		return event
	}
	t.Errorf("NDJSON line has event %q, want one of stage_start/heartbeat/stage_end: %s", event, line)
	return ""
}

// e40I03MustReadFile reads path and fails the test on error. Helper name is
// prefixed e40I03 (distinct from e40_i01_corpus_contract_test.go's e40*
// helpers) since both files share package contracts.
func e40I03MustReadFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// e40I03LastLineContaining returns the last line of content containing
// substr, or "" if none does. "Last" matters for the heartbeat check: run.log
// can accumulate more than one heartbeat line while the test polls, and
// AC-T1/AC-07 ask for the *latest* heartbeat. Line-scoping (vs. a whole-file
// strings.Contains) is what makes these field checks non-vacuous: without
// it, an earlier stage_start line's entity/status/agent/provider tokens
// would satisfy a heartbeat-field assertion even if the heartbeat renderer
// dropped those fields entirely.
func e40I03LastLineContaining(content, substr string) string {
	var last string
	for _, line := range strings.Split(content, "\n") {
		if strings.Contains(line, substr) {
			last = line
		}
	}
	return last
}
