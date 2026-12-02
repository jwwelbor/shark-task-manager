// Package contracts — I-03 / X-08 contract tests for E40-F04's run-liveness
// recorder (spec.md D7, shape source architecture.md#run-liveness-contract).
//
// Both fixed-name tests below are CI-gated and environment-free per D7: no
// spawned agent, no scratch project, no database.
//
// TestTC001_I03LivenessContract drives runner.RunController.Run in process
// with the stub transitioner/action-service/dispatcher fixtures, matching
// D7's exact mechanism. D7/test-plan.md ask this file to reuse
// controller_test.go's MockTransitioner/MockActionService/MockDispatcher/
// MockCascadeChildrenService "verbatim". That instruction turns out to be
// unsatisfiable as written: those types are declared in
// internal/runner/controller_test.go, a _test.go file, which Go does not
// compile into the importable "runner" package — package contracts (a
// different package entirely) cannot see them regardless of exported name.
// This file instead:
//   - reuses config.MockActionService (= action.MockActionService), which
//     genuinely is exported from internal/config/action/mock_service.go and
//     is the same shape controller_test.go's copy hand-mirrors, and
//   - declares minimal local stub types for runner.EntityTransitioner and
//     runner.AgentDispatcher, the two seams with no exported mock anywhere
//     in the module, implementing only what TC-001's single-stage flow
//     exercises.
//
// TestTC002_X08StdoutPurity covers the source-guard half only (go/parser
// over run.go's AST) plus the AC-03 confirmation. The runtime half — which
// test-plan.md's Caller-Path Contract names as calling the unexported
// outputRunResult(result) directly — cannot be written in this package for
// the same Go-visibility reason and instead lives in
// internal/cli/commands/run_stdout_purity_test.go as
// TestTC002_X08StdoutPurityRuntimeHalf. This split is intentional: spec.md's
// own rationale for putting TC-002 in tests/contracts/ is specifically the
// source guard's environment-free, cross-epic-inheritable nature
// (spec.md:429-435) — the runtime half was never the part that needed to
// live here.
//
// Naming/placement otherwise follows e40_i01_corpus_contract_test.go:
// package contracts, TestTC00N_... names, real files, no DB.
package contracts

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// ---------------------------------------------------------------------------
// TC-001: I-03 producer shape + per-event durability
// ---------------------------------------------------------------------------

// e40I03StubTransitioner is a minimal local runner.EntityTransitioner stub.
// TC-001's flow never calls TransitionStatus (the spawn_agent stage's
// post-dispatch GetNextStatus reports zero AvailableTransitions, so the
// controller records an implicit transition itself — see controller.go's
// handleSpawnAgent), so that method is intentionally unimplemented.
type e40I03StubTransitioner struct {
	getNextStatusFunc func(ctx context.Context, key string) (*services.NextStatusInfo, error)
}

func (s *e40I03StubTransitioner) GetNextStatus(ctx context.Context, key string) (*services.NextStatusInfo, error) {
	return s.getNextStatusFunc(ctx, key)
}

func (s *e40I03StubTransitioner) TransitionStatus(ctx context.Context, key, targetStatus string, opts services.TransitionOptions) (*services.TransitionResult, error) {
	return nil, fmt.Errorf("e40I03StubTransitioner.TransitionStatus: not implemented (TC-001's flow never calls it)")
}

var _ runner.EntityTransitioner = (*e40I03StubTransitioner)(nil)

// e40I03StubDispatcher is a minimal local runner.AgentDispatcher stub whose
// Dispatch delegates to a test-supplied func — used to block the controller
// mid-stage (test-plan.md TC-001 precondition: "configured for one entity
// that opens a dispatch stage and does not return before the test reads
// run.log").
type e40I03StubDispatcher struct {
	dispatchFunc func(ctx context.Context, input runner.DispatchInput) (*runner.DispatchResult, error)
}

func (d *e40I03StubDispatcher) Dispatch(ctx context.Context, input runner.DispatchInput) (*runner.DispatchResult, error) {
	return d.dispatchFunc(ctx, input)
}

func (d *e40I03StubDispatcher) Name() string { return "e40-i03-stub" }

func (d *e40I03StubDispatcher) BuildCommand(input runner.DispatchInput) (string, error) {
	return "e40-i03-stub-cmd", nil
}

var _ runner.AgentDispatcher = (*e40I03StubDispatcher)(nil)

// e40I03NDJSONRequiredKeys are D3's "always present" NDJSON fields (D3's
// table: ts, run_id, event, entity_key, iteration, status, action,
// stage_elapsed_ms, total_elapsed_ms are always present; agent_type/provider
// are omitted, not empty-valued, when unset — not asserted as "required"
// here for that reason).
var e40I03NDJSONRequiredKeys = []string{
	"ts", "run_id", "event", "entity_key", "iteration", "status", "action",
	"stage_elapsed_ms", "total_elapsed_ms",
}

// TestTC001_I03LivenessContract is I-03's shared-contract evidence, reused
// verbatim by E40-F02 per this task's spec (T-E40-F04-006.md). It drives
// RunController.Run in process (D7's exact mechanism) with the recorder
// wired via RunOptions.Progress exactly as run.go wires it, captures stderr
// through an os.Pipe swap, and — critically — reads run.log from disk while
// the dispatch stage is still open and BEFORE Finish() is ever called, which
// is what proves REQ-F-010's per-event durability rather than
// flush-at-end.
//
// Design decision on the heartbeat clause: spec.md D7's narrative describes
// TC-001 as asserting "the corresponding stage lines" without naming
// heartbeat explicitly, and the sibling unit test
// (internal/runner/liveness_test.go's TestLiveness_TC019_ReadBeforeCloseDurability)
// asserts durability using only stage_start. But this task's own AC-T1 and
// spec.md's AC-07 both explicitly say "stage_start and latest heartbeat", so
// this test follows that more specific, task-proximate wording (Rule 7):
// it lets the recorder's real fixed-10s ticker (Start()) run and blocks the
// stub dispatcher until a real heartbeat line lands in run.log. That costs
// ~10-15s of wall clock — a deliberate, documented trade against a faster
// but AC-incomplete test.
func TestTC001_I03LivenessContract(t *testing.T) {
	root := t.TempDir()
	runID := uuid.New().String()
	entityKey := "T-E40-F04-006"

	// Capture stderr through an os.Pipe swap (D7's mechanism) via a
	// background reader so partial output can be inspected mid-run.
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	stderr := &e40I03Stderr{orig: os.Stderr, pw: pw, pr: pr, mu: &sync.Mutex{}, buf: &strings.Builder{}, done: make(chan struct{})}
	os.Stderr = pw
	go func() {
		defer close(stderr.done)
		chunk := make([]byte, 4096)
		for {
			n, rerr := pr.Read(chunk)
			stderr.write(chunk[:n])
			if rerr != nil {
				return
			}
		}
	}()
	defer stderr.restoreIfActive()

	rec, proceed, runDone := e40I03StartLiveRun(t, root, runID, entityKey)

	// AC-T1/AC-07: run.log is durable while the stage is still open and
	// Finish() has not been called anywhere yet.
	logPath := rec.LogPath()
	e40I03RequireOpenStageLine(t, logPath, "  stage_start  ", entityKey, false)
	e40I03RequireOpenStageLine(t, logPath, "  heartbeat  ", entityKey, true)

	close(proceed) // unblock the dispatch and let the run finish
	result := e40I03AwaitRun(t, runDone)

	// Mirror run.go's teardown order (D6 edit 2): Stop() before Finish().
	rec.Stop()
	rec.Finish(result)
	stderr.restore()

	if finalLog := e40I03MustReadFile(t, logPath); !strings.Contains(finalLog, "stage_end") {
		t.Errorf("run.log missing stage_end after Finish(); got:\n%s", finalLog)
	}
	e40I03CheckNDJSON(t, stderr.text())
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

// ---------------------------------------------------------------------------
// TC-002: X-08 stdout purity — source-guard half (+ AC-03 confirmation)
// ---------------------------------------------------------------------------

// e40I03SyntheticGoodSource is a well-formed fixture (every stdout-writer
// call site inside outputRunResult) used to prove the guard below doesn't
// flag a clean file.
const e40I03SyntheticGoodSource = `package commands

import (
	"fmt"
	"os"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
)

func runRun() error {
	fmt.Fprintf(os.Stderr, "warning: something failed\n")
	return outputRunResult(nil)
}

func outputRunResult(result interface{}) error {
	fmt.Printf("Run complete\n")
	fmt.Println("done")
	cli.Success("ok")
	os.Stdout.Write([]byte("bytes\n"))
	return nil
}
`

// e40I03SyntheticBadSource adds a cli.Warning(...) call inside runRun,
// outside outputRunResult — test-plan.md TC-002's stated negative case
// ("A cli.Warning(...) call added anywhere in run.go outside
// outputRunResult fails the guard").
const e40I03SyntheticBadSource = `package commands

import (
	"fmt"
	"os"

	cli "github.com/jwwelbor/shark-task-manager/internal/cli"
)

func runRun() error {
	fmt.Fprintf(os.Stderr, "warning: something failed\n")
	cli.Warning("leaked warning")
	return outputRunResult(nil)
}

func outputRunResult(result interface{}) error {
	fmt.Printf("Run complete\n")
	return nil
}
`

// TestTC002_X08StdoutPurity is X-08's durable, cross-epic-inheritable
// artifact (spec.md:421-435): the go/parser source guard over
// internal/cli/commands/run.go, widened per test-plan.md beyond the literal
// D7 wording to also flag fmt.Fprint* targeting os.Stdout, os.Stdout.Write,
// and cli.Success/Warning/Info/OutputTable/Title — not just bare
// fmt.Print/Printf/Println. The runtime half of TC-002 (AC-02's first
// clause) lives in internal/cli/commands/run_stdout_purity_test.go as
// TestTC002_X08StdoutPurityRuntimeHalf; see this file's package doc comment
// for why.
func TestTC002_X08StdoutPurity(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	commandsDir := filepath.Join(repoRoot, "internal", "cli", "commands")

	t.Run("every_stdout_write_site_is_inside_outputRunResult", func(t *testing.T) {
		// run.go was split; every non-test run*.go file is part of the run path.
		var violations []string
		for _, name := range []string{"run.go", "run_adapters.go", "run_checkout.go", "run_leases.go", "run_preflight.go", "run_session.go", "run_session_launch.go", "run_session_prepare.go"} {
			safe := ""
			if name == "run.go" {
				safe = "outputRunResult"
			}
			violations = append(violations, e40I03FindStdoutWriteViolations(t, filepath.Join(commandsDir, name), safe)...)
		}
		if len(violations) != 0 {
			t.Fatalf("run path has stdout-writer call sites outside outputRunResult (X-08 violation):\n%s", strings.Join(violations, "\n"))
		}
	})

	// AC-T4: the source guard also confirms AC-03 — the --worktree cleanup
	// defer's warning specifically targets os.Stderr via fmt.Fprintf. This
	// is a positive confirmation, not merely "not flagged by the guard
	// above" (a missing warning call entirely would also pass that
	// vacuously).
	t.Run("worktree_cleanup_warning_targets_stderr", func(t *testing.T) {
		e40I03AssertWorktreeCleanupWarningTargetsStderr(t, commandsDir)
	})

	t.Run("well_formed_fixture_has_no_violations", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "synthetic_run.go")
		if werr := os.WriteFile(path, []byte(e40I03SyntheticGoodSource), 0o644); werr != nil {
			t.Fatalf("write synthetic fixture: %v", werr)
		}
		violations := e40I03FindStdoutWriteViolations(t, path, "outputRunResult")
		if len(violations) != 0 {
			t.Fatalf("expected no violations for a well-formed fixture, got: %v", violations)
		}
	})

	// Negative case (test-plan.md): a cli.Warning(...) call added outside
	// outputRunResult must be flagged — proving the guard actually bites
	// rather than passing vacuously.
	t.Run("negative_case_cli_Warning_outside_outputRunResult_is_flagged", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "synthetic_run.go")
		if werr := os.WriteFile(path, []byte(e40I03SyntheticBadSource), 0o644); werr != nil {
			t.Fatalf("write synthetic fixture: %v", werr)
		}
		violations := e40I03FindStdoutWriteViolations(t, path, "outputRunResult")
		if !e40I03ContainsSubstring(violations, "cli.Warning") {
			t.Fatalf("expected the guard to flag cli.Warning outside outputRunResult, got: %v", violations)
		}
	})
}

// e40I03FindStdoutWriteViolations parses the Go source file at path and
// returns one description per call site matching TC-002's widened
// stdout-writer class (test-plan.md AC-02: fmt.Print/Printf/Println;
// fmt.Fprint/Fprintf/Fprintln targeting os.Stdout; os.Stdout.Write;
// cli.Success/Warning/Info/OutputTable/Title) that lies OUTSIDE the named
// safe function's body. An empty slice means the file is X-08-clean.
func e40I03FindStdoutWriteViolations(t *testing.T, path, safeFuncName string) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}

	safeFunc := e40I03FindFunc(file, safeFuncName)
	if safeFunc == nil && safeFuncName != "" {
		t.Fatalf("%s does not declare a %s function", path, safeFuncName)
	}
	within := func(pos token.Pos) bool {
		return safeFunc != nil && pos >= safeFunc.Pos() && pos <= safeFunc.End()
	}

	var violations []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		kind, matched := e40I03ClassifyStdoutCall(call)
		if !matched || within(call.Pos()) {
			return true
		}
		violations = append(violations, fmt.Sprintf("%s at %s", kind, fset.Position(call.Pos())))
		return true
	})
	return violations
}

// e40I03ClassifyStdoutCall reports whether call matches TC-002's widened
// stdout-writer class, and a short label for diagnostics.
func e40I03ClassifyStdoutCall(call *ast.CallExpr) (string, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	if sel.Sel.Name == "Write" {
		return e40I03ClassifyOsStdoutWrite(sel)
	}
	pkgIdent, ok := sel.X.(*ast.Ident)
	if !ok {
		return "", false
	}
	switch pkgIdent.Name {
	case "fmt":
		return e40I03ClassifyFmt(call, sel)
	case "cli":
		switch sel.Sel.Name {
		case "Success", "Warning", "Info", "OutputTable", "Title":
			return "cli." + sel.Sel.Name, true
		}
	}
	return "", false
}

// e40I03IsOsStdout reports whether expr is the selector os.Stdout.
func e40I03IsOsStdout(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "os" && sel.Sel.Name == "Stdout"
}

// e40I03ClassifyOsStdoutWrite matches os.Stdout.Write(...).
func e40I03ClassifyOsStdoutWrite(sel *ast.SelectorExpr) (string, bool) {
	if e40I03IsOsStdout(sel.X) {
		return "os.Stdout.Write", true
	}
	return "", false
}

// e40I03ClassifyFmt matches fmt.Print* and fmt.Fprint* targeting os.Stdout.
func e40I03ClassifyFmt(call *ast.CallExpr, sel *ast.SelectorExpr) (string, bool) {
	switch sel.Sel.Name {
	case "Print", "Printf", "Println":
		return "fmt." + sel.Sel.Name, true
	case "Fprint", "Fprintf", "Fprintln":
		if len(call.Args) > 0 && e40I03IsOsStdout(call.Args[0]) {
			return "fmt." + sel.Sel.Name + "(os.Stdout, ...)", true
		}
	}
	return "", false
}

func e40I03ContainsSubstring(items []string, substr string) bool {
	for _, item := range items {
		if strings.Contains(item, substr) {
			return true
		}
	}
	return false
}

// e40I03AssertWorktreeCleanupWarningTargetsStderr confirms the worktree
// cleanup warnings can only reach stderr: runCheckout.cleanup writes solely
// through fmt.Fprintf to its warn writer (never fmt.Print*), and runRun
// hands teardown os.Stderr as that writer. The runtime half is
// internal/cli/commands/run_session_test.go.
func e40I03AssertWorktreeCleanupWarningTargetsStderr(t *testing.T, commandsDir string) {
	t.Helper()
	cleanup := e40I03ParseFunc(t, filepath.Join(commandsDir, "run_checkout.go"), "cleanup")
	if e40I03CountFmtCalls(t, cleanup) == 0 {
		t.Fatal("runCheckout.cleanup writes no warning through fmt.Fprintf")
	}
	runRun := e40I03ParseFunc(t, filepath.Join(commandsDir, "run_session.go"), "runRun")
	if !e40I03DefersTeardownWithStderr(runRun) {
		t.Fatal("runRun must defer teardown(os.Stderr) so cleanup warnings stay off stdout")
	}
}

// e40I03CountFmtCalls counts fmt calls in fn, failing on any that is not
// fmt.Fprintf.
func e40I03CountFmtCalls(t *testing.T, fn *ast.FuncDecl) int {
	t.Helper()
	count := 0
	ast.Inspect(fn, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "fmt" {
			if sel.Sel.Name != "Fprintf" {
				t.Errorf("runCheckout.cleanup calls fmt.%s; only fmt.Fprintf to the warn writer is allowed", sel.Sel.Name)
			}
			count++
		}
		return true
	})
	return count
}

// e40I03DefersTeardownWithStderr reports whether fn has `defer x.teardown(os.Stderr)`.
func e40I03DefersTeardownWithStderr(fn *ast.FuncDecl) bool {
	found := false
	ast.Inspect(fn, func(n ast.Node) bool {
		def, ok := n.(*ast.DeferStmt)
		if !ok {
			return true
		}
		sel, ok := def.Call.Fun.(*ast.SelectorExpr)
		if ok && sel.Sel.Name == "teardown" && len(def.Call.Args) == 1 {
			arg, isSel := def.Call.Args[0].(*ast.SelectorExpr)
			pkg, isIdent := ast.Expr(nil), false
			if isSel {
				pkg = arg.X
				_, isIdent = pkg.(*ast.Ident)
			}
			if isSel && isIdent && pkg.(*ast.Ident).Name == "os" && arg.Sel.Name == "Stderr" {
				found = true
			}
		}
		return true
	})
	return found
}

func e40I03FindFunc(file *ast.File, name string) *ast.FuncDecl {
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == name {
			return fn
		}
	}
	return nil
}

func e40I03ParseFunc(t *testing.T, path, name string) *ast.FuncDecl {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	fn := e40I03FindFunc(file, name)
	if fn == nil {
		t.Fatalf("%s does not declare %s", path, name)
	}
	return fn
}
