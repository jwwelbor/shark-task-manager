package runner

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
)

// TestAgyHelperProcess is a subprocess test helper invoked by fixtureCommand.
func TestAgyHelperProcess(t *testing.T) {
	if os.Getenv("GO_TEST_AGY_HELPER") != "1" {
		return
	}
	args := helperArgsAfterSeparator(os.Args)
	if len(args) == 0 {
		os.Exit(0)
	}
	runAgyHelperAction(args)
}

func helperArgsAfterSeparator(args []string) []string {
	for i, arg := range args {
		if arg == "--" {
			return args[i+1:]
		}
	}
	return nil
}

func runAgyHelperAction(args []string) {
	switch args[0] {
	case "sleep":
		if len(args) > 1 && args[1] != "" {
			if conn, err := net.Dial("tcp", args[1]); err == nil {
				_ = conn.Close()
			}
		}
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "invalid_utf8":
		fmt.Printf(`{"status":"SUCCESS","response":"%s"}`, []byte{0xff})
		os.Exit(0)
	case "raw":
		emitRawAndExit(args[1:], 0)
	case "raw_exit":
		emitRawAndExit(args[1:], 1)
	case "fixture":
		emitFixtureAndExit(args[1:])
	}
	os.Exit(0)
}

const helperFixtureSetupExitCode = 98

func parseHelperExitCode(raw string) int {
	code, err := strconv.Atoi(raw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid fixture exit code %q: %v\n", raw, err)
		os.Exit(helperFixtureSetupExitCode)
	}
	return code
}

func emitRawAndExit(args []string, defaultCode int) {
	if len(args) > 0 {
		fmt.Print(args[0])
	}
	code := defaultCode
	if len(args) > 1 {
		code = parseHelperExitCode(args[1])
	}
	os.Exit(code)
}

func emitFixtureAndExit(args []string) {
	if len(args) > 0 && args[0] != "" {
		data, err := os.ReadFile(args[0])
		if err != nil {
			fmt.Fprintf(os.Stderr, "read stdout fixture: %v", err)
			os.Exit(99)
		}
		_, _ = os.Stdout.Write(data)
	}
	if len(args) > 1 && args[1] != "" {
		data, err := os.ReadFile(args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "read stderr fixture: %v", err)
			os.Exit(99)
		}
		_, _ = os.Stderr.Write(data)
	}
	code := 0
	if len(args) > 2 {
		code = parseHelperExitCode(args[2])
	}
	os.Exit(code)
}

func launcherFixturePath(t *testing.T, launcher, name string) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("testdata", "launchers", launcher, name))
	require.NoError(t, err)
	return abs
}

func readLauncherFixture(t *testing.T, launcher, name string) string {
	t.Helper()
	data, err := os.ReadFile(launcherFixturePath(t, launcher, name))
	require.NoError(t, err)
	return string(data)
}

func agyHelperCmd(t *testing.T, captured *capturedCmd, action string, extra ...string) func(context.Context, string, ...string) *exec.Cmd {
	t.Helper()
	covDir := t.TempDir()
	return func(ctx context.Context, name string, args ...string) *exec.Cmd {
		if captured != nil {
			captured.name = name
			captured.args = append([]string(nil), args...)
		}
		cs := append([]string{"-test.run=TestAgyHelperProcess", "--", action}, extra...)
		cmd := exec.CommandContext(ctx, os.Args[0], cs...)
		cmd.Env = []string{"GO_TEST_AGY_HELPER=1", "GOCOVERDIR=" + covDir}
		if captured != nil {
			captured.cmd = cmd
		}
		return cmd
	}
}

func TestTC05a_AgyDispatcher_BuildCommand(t *testing.T) {
	d := NewAgyDispatcher()
	require.Equal(t, "agy", d.Name())

	cmd, err := d.BuildCommand(DispatchInput{
		Instruction: "implement feature",
		Model:       "gemini-4-neon",
		Effort:      "high",
		MaxTurns:    5,
		AllowedTools: []string{
			"Read",
		},
		DisallowedTools: []string{"Bash(rm*)"},
	})
	require.NoError(t, err)
	assert.Equal(t, "agy -p 'implement feature' --output-format json --model gemini-4-neon --effort high", cmd)
	assert.NotContains(t, cmd, "--dangerously-skip-permissions")
	assert.NotContains(t, cmd, "--print-timeout")
	assert.NotContains(t, cmd, "--disallowedTools")
	assert.NotContains(t, cmd, "--allowedTools")
	assert.NotContains(t, cmd, "--max-turns")

	minimal, err := d.BuildCommand(DispatchInput{Instruction: "hello", Model: "gemini-4.5_neon"})
	require.NoError(t, err)
	assert.Equal(t, "agy -p hello --output-format json --model gemini-4.5_neon", minimal)

	bare, err := d.BuildCommand(DispatchInput{Instruction: "hello"})
	require.NoError(t, err)
	assert.Equal(t, "agy -p hello --output-format json", bare)

	_, err = d.BuildCommand(DispatchInput{Instruction: "bad\x00input"})
	require.ErrorIs(t, err, errShellQuoteNUL)
}

func TestTC05a_AgyDispatcher_Preflight(t *testing.T) {
	dMissing := &AgyDispatcher{lookPathFunc: failedLookPath}
	err := dMissing.Preflight(DispatchInput{Model: "gemini-4-neon", Effort: "low"})
	var toolErr *ToolNotFoundError
	require.ErrorAs(t, err, &toolErr)
	assert.Equal(t, "agy", toolErr.Tool)

	dFound := &AgyDispatcher{lookPathFunc: successLookPath}
	require.NoError(t, dFound.Preflight(DispatchInput{Model: "gemini-4-neon", Effort: "low"}))
	require.Error(t, dFound.Preflight(DispatchInput{Model: "gemini-4-neon", Effort: "turbo"}))
	require.ErrorIs(t, dFound.Preflight(DispatchInput{Model: "bad\x00model"}), errShellQuoteNUL)
}

func TestTC05a_AgyDispatcher_LegacyNarrationFixture(t *testing.T) {
	var captured capturedCmd
	d := &AgyDispatcher{
		cmdFactory:   agyHelperCmd(t, &captured, "fixture", launcherFixturePath(t, "agy", "success_legacy_narration.json"), "", "0"),
		lookPathFunc: successLookPath,
	}

	res, err := d.Dispatch(context.Background(), DispatchInput{
		Instruction: "check tests",
		Model:       "gemini-4-neon",
		Effort:      "medium",
	})
	require.NoError(t, err)
	require.NotNil(t, res)
	require.NotNil(t, res.WorkerReply)
	assert.Equal(t, "agy", captured.name)
	assert.Equal(t, []string{"-p", "check tests", "--output-format", "json", "--model", "gemini-4-neon", "--effort", "medium"}, captured.args)
	assert.Empty(t, res.ReportedModel)
	require.NotNil(t, res.OutputTokens)
	assert.Equal(t, 42, *res.OutputTokens)

	outcome, specified, err := recommendedOutcome(res.Reply())
	require.NoError(t, err)
	assert.True(t, specified)
	assert.Equal(t, "pass", outcome)
}

func newTC05aGateCoordinator(t *testing.T) (*gatepersist.Coordinator, *fakeTransitioner) {
	t.Helper()
	transitioner := &fakeTransitioner{status: map[string]string{"E07-F46": "in_code_review"}}
	coord := newSharedNoteCoordinator(
		fakeStatusValidator{valid: map[string]bool{"in_code_review": true, "ready_for_approval": true}},
		transitioner, transitioner, &fakeLeaseReleaser{}, transitioner,
	)
	return coord, transitioner
}

func tc05aGateIngestRequest(t *testing.T, coord *gatepersist.Coordinator, reply string) GateIngestRequest {
	t.Helper()
	return GateIngestRequest{
		EnvelopeBytes: []byte(reply),
		Coordinator:   coord,
		ProjectRoot:   t.TempDir(),
		RunID:         "run-agy0000000000000000000000001",
		EntityKey:     "E07-F46",
		EntityType:    models.EntityTypeFeature,
		SourceStatus:  "in_code_review",
		Gate:          "code_review",
		Session:       gatepersist.Session{ID: "sess-agy-1"},
		OutcomeRoles:  map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess},
		Outcomes:      map[string]string{"pass": "ready_for_approval"},
	}
}

func TestTC05a_AgyDispatcher_GateResultV1Fixture(t *testing.T) {
	d := &AgyDispatcher{
		cmdFactory:   agyHelperCmd(t, nil, "fixture", launcherFixturePath(t, "agy", "success_gate_result_v1.json"), "", "0"),
		lookPathFunc: successLookPath,
	}

	res, err := d.Dispatch(context.Background(), DispatchInput{
		Instruction:    "run gate review",
		ResultContract: resultContractGateResultV1,
		Model:          "gemini-4-neon",
	})
	require.NoError(t, err)
	require.NotNil(t, res.WorkerReply)
	assert.True(t, strings.HasPrefix(strings.TrimSpace(res.Reply()), "{"))

	coord, transitioner := newTC05aGateCoordinator(t)
	ingested, err := IngestGateResult(context.Background(), tc05aGateIngestRequest(t, coord, res.Reply()))
	require.NoError(t, err)
	assert.Equal(t, "ready_for_approval", ingested.ToStatus)
	assert.Equal(t, "ready_for_approval", transitioner.status["E07-F46"])
}

func TestTC05a_AgyDispatcher_ProseWrappedGateResultRejected(t *testing.T) {
	d := &AgyDispatcher{
		cmdFactory:   agyHelperCmd(t, nil, "fixture", launcherFixturePath(t, "agy", "invalid_gate_with_prose.json"), "", "0"),
		lookPathFunc: successLookPath,
	}

	res, err := d.Dispatch(context.Background(), DispatchInput{
		Instruction:    "run gate review",
		ResultContract: resultContractGateResultV1,
		Model:          "gemini-4-neon",
	})
	require.NoError(t, err)
	require.NotNil(t, res.WorkerReply)

	coord, transitioner := newTC05aGateCoordinator(t)
	_, err = IngestGateResult(context.Background(), tc05aGateIngestRequest(t, coord, res.Reply()))
	require.Error(t, err)
	assert.Equal(t, "in_code_review", transitioner.status["E07-F46"])
}

func TestTC05a_AgyDispatcher_InvalidEnvelopesRejected(t *testing.T) {
	cases := []struct {
		name   string
		action string
		arg    string
	}{
		{"not json", "raw", "plain text"},
		{"empty object", "raw", "{}"},
		{"duplicate status key", "raw", `{"status":"SUCCESS","status":"SUCCESS","response":"ok"}`},
		{"duplicate response key", "raw", `{"status":"SUCCESS","response":"a","response":"b"}`},
		{"duplicate nested usage output_tokens", "raw", `{"status":"SUCCESS","response":"ok","usage":{"output_tokens":42,"output_tokens":0}}`},
		{"unicode fold usage then long-s", "raw", `{"status":"SUCCESS","response":"ok","usage":{"output_tokens":42},"u\u017fage":{"output_tokens":0}}`},
		{"unicode fold long-s then usage", "raw", `{"status":"SUCCESS","response":"ok","u\u017fage":{"output_tokens":0},"usage":{"output_tokens":42}}`},
		{"unicode fold output_tokens then long-s", "raw", `{"status":"SUCCESS","response":"ok","usage":{"output_tokens":42,"output_token\u017f":0}}`},
		{"unicode fold long-s then output_tokens", "raw", `{"status":"SUCCESS","response":"ok","usage":{"output_token\u017f":0,"output_tokens":42}}`},
		{"trailing garbage", "raw", `{"status":"SUCCESS","response":"ok"} trailing`},
		{"second object", "raw", `{"status":"SUCCESS","response":"ok"} {}`},
		{"empty response", "raw", `{"status":"SUCCESS","response":"   "}`},
		{"error status", "raw", `{"status":"ERROR","response":"ok","error":"failed"}`},
		{"non-empty error on success", "raw", `{"status":"SUCCESS","response":"ok","error":"partial"}`},
		{"timeout finished_reason", "raw", `{"status":"SUCCESS","response":"ok","finished_reason":"print_timeout"}`},
		{"invalid utf8", "invalid_utf8", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			extra := []string{}
			if tc.arg != "" {
				extra = append(extra, tc.arg)
			}
			d := &AgyDispatcher{cmdFactory: agyHelperCmd(t, nil, tc.action, extra...), lookPathFunc: successLookPath}
			res, err := d.Dispatch(context.Background(), DispatchInput{Instruction: "hi"})
			var envErr *InvalidProviderEnvelopeError
			require.ErrorAs(t, err, &envErr)
			assert.Equal(t, "invalid agy provider envelope", err.Error())
			require.NotNil(t, res)
			assert.Nil(t, res.WorkerReply)
		})
	}
}

func TestTC05a_AgyDispatcher_WorkingDirEnvAndNonZeroExit(t *testing.T) {
	var captured capturedCmd
	workDir := t.TempDir()
	d := &AgyDispatcher{
		cmdFactory:   agyHelperCmd(t, &captured, "fixture", launcherFixturePath(t, "agy", "quota_exit3.json"), "", "3"),
		lookPathFunc: successLookPath,
	}

	res, err := d.Dispatch(context.Background(), DispatchInput{
		Instruction: "check",
		WorkingDir:  workDir,
		Env:         []string{"SHARK_TEST_ENV=1"},
	})
	var failedErr *AgentFailedError
	require.ErrorAs(t, err, &failedErr)
	assert.Equal(t, 3, failedErr.ExitCode)
	require.NotNil(t, res)
	assert.Equal(t, 3, res.ExitCode)
	assert.Equal(t, workDir, captured.cmd.Dir)
	assert.Contains(t, captured.cmd.Env, "SHARK_TEST_ENV=1")

	class, tokens := ClassifyAgy(res, err)
	assert.Equal(t, routing.FailureQuotaExhausted, class)
	require.NotNil(t, tokens)
	assert.Equal(t, 0, *tokens)
	assert.True(t, IsPreWorkFailure(class, tokens))
}

func TestTC05a_AgyDispatcher_ContextCancellation(t *testing.T) {
	t.Run("pre-canceled context returns context.Canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		d := &AgyDispatcher{
			cmdFactory:   agyHelperCmd(t, nil, "sleep"),
			lookPathFunc: successLookPath,
		}
		_, err := d.Dispatch(ctx, DispatchInput{Instruction: "test"})
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("active child terminates promptly on cancel", testAgyActiveChildCancellation)
}

func testAgyActiveChildCancellation(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var captured capturedCmd
	d := &AgyDispatcher{
		cmdFactory:   agyHelperCmd(t, &captured, "sleep", ln.Addr().String()),
		lookPathFunc: successLookPath,
	}

	errCh := make(chan error, 1)
	go func() {
		_, dispatchErr := d.Dispatch(ctx, DispatchInput{Instruction: "test"})
		errCh <- dispatchErr
	}()

	require.NoError(t, ln.(*net.TCPListener).SetDeadline(time.Now().Add(5*time.Second)))
	conn, err := ln.Accept()
	require.NoError(t, err, "child process must signal readiness before cancel")
	_ = conn.Close()

	start := time.Now()
	cancel()

	select {
	case dispatchErr := <-errCh:
		require.Error(t, dispatchErr)
		assert.ErrorIs(t, ctx.Err(), context.Canceled)
		require.NotNil(t, captured.cmd)
		require.NotNil(t, captured.cmd.ProcessState, "child process must have terminated")
		assert.Less(t, time.Since(start), 5*time.Second)
	case <-time.After(5 * time.Second):
		t.Fatal("Dispatch did not return promptly after canceling active child")
	}
}

func TestAgyHelperProcess_InvalidExitCodeFailsLoudly(t *testing.T) {
	cases := []struct {
		name   string
		action string
		args   []string
	}{
		{"raw_exit invalid code", "raw_exit", []string{"{}", "not-an-int"}},
		{"fixture invalid code", "fixture", []string{"", "", "not-an-int"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := &AgyDispatcher{
				cmdFactory:   agyHelperCmd(t, nil, tc.action, tc.args...),
				lookPathFunc: successLookPath,
			}
			res, err := d.Dispatch(context.Background(), DispatchInput{Instruction: "hi"})
			var failedErr *AgentFailedError
			require.ErrorAs(t, err, &failedErr)
			assert.Equal(t, helperFixtureSetupExitCode, failedErr.ExitCode)
			require.NotNil(t, res)
			assert.Equal(t, helperFixtureSetupExitCode, res.ExitCode)
			assert.Contains(t, res.Stderr, "invalid fixture exit code")
		})
	}
}
