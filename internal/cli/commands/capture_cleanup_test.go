package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/testcapture"
	"github.com/stretchr/testify/require"
)

type trackedCaptureReader struct {
	io.ReadCloser
	writer  *os.File
	drained bool
}

func (r *trackedCaptureReader) Close() error {
	err := r.ReadCloser.Close()
	r.drained = true
	return err
}

func TestB108_TwoStreamCapturesReleaseOnAbnormalExit(t *testing.T) {
	const probe = "SHARK_TEST_TWO_CAPTURE_PROBE"
	if mode := os.Getenv(probe); mode != "" {
		runTwoStreamCaptureProbe(t, mode)
		return
	}
	for _, helper := range []string{"sprint", "dispatch", "sharkdata"} {
		for _, mode := range []string{"panic", "goexit", "allocation"} {
			t.Run(helper+"/"+mode, func(t *testing.T) {
				checkTwoStreamCaptureSubprocess(t, probe, helper, mode)
			})
		}
	}
}

func checkTwoStreamCaptureSubprocess(t *testing.T, env, helper, mode string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run", "^TestB108_TwoStreamCapturesReleaseOnAbnormalExit$")
	cmd.Env = append(os.Environ(), env+"="+helper+"/"+mode)
	out, err := cmd.CombinedOutput()
	require.NoError(t, ctx.Err(), "capture cleanup stalled")
	require.Contains(t, string(out), "capture release verified", "%s", out)
	if mode == "allocation" {
		require.Error(t, err)
		require.Contains(t, string(out), "stderr pipe: second pipe unavailable")
	} else {
		require.NoError(t, err, "%s", out)
	}
}

func runTwoStreamCaptureProbe(t *testing.T, testCase string) {
	t.Helper()
	name, mode, _ := strings.Cut(testCase, "/")
	originalOut, originalErr := os.Stdout, os.Stderr
	sentinel := errors.New("preserved capture panic")
	var opened []*trackedCaptureReader
	pipe := func() (io.ReadCloser, *os.File, error) {
		if len(opened) == 1 && mode == "allocation" {
			return nil, nil, errors.New("second pipe unavailable")
		}
		r, w, err := testcapture.NewDrainingPipe()
		if err != nil {
			return nil, nil, err
		}
		tracked := &trackedCaptureReader{ReadCloser: r, writer: w}
		opened = append(opened, tracked)
		return tracked, w, nil
	}
	run := func() error {
		if mode == "panic" {
			panic(sentinel)
		}
		runtime.Goexit()
		return nil
	}
	recovered := make(chan any, 1)
	go func() {
		defer func() { recovered <- recover() }()
		runCaptureProbe(t, name, pipe, run)
	}()
	got := <-recovered
	checkCaptureProbeOutcome(t, mode, got, sentinel, opened)
	require.Same(t, originalOut, os.Stdout)
	require.Same(t, originalErr, os.Stderr)
	_, _ = fmt.Fprintln(originalOut, "capture release verified")
}

func runCaptureProbe(t *testing.T, name string, open testcapture.PipeOpener, run func() error) {
	t.Helper()
	switch name {
	case "sprint":
		_, _, _ = b108CaptureWithPipe(t, open, run)
	case "dispatch":
		_ = captureB036Execution(t, open, nil, run)
	case "sharkdata":
		_, _ = captureSharkdataWithPipe(t, open, func() { _ = run() })
	default:
		t.Errorf("unexpected capture helper %q", name)
	}
}

func checkCaptureProbeOutcome(t *testing.T, mode string, got any, want error, opened []*trackedCaptureReader) {
	t.Helper()
	switch mode {
	case "panic":
		require.Same(t, want, got)
	case "allocation":
		require.Len(t, opened, 1)
	default:
		require.Nil(t, got)
	}
	if mode != "allocation" {
		require.Len(t, opened, 2)
	}
	for _, r := range opened {
		_, err := r.writer.WriteString("writer must already be closed")
		require.ErrorIs(t, err, os.ErrClosed)
		require.True(t, r.drained)
	}
}

func TestB108_SingleStreamCapturesPreserveOutputAndError(t *testing.T) {
	sentinel := errors.New("callback return")
	marker := "distinct stdout marker"
	for name, capture := range map[string]func(*testing.T, func() error) (string, error){
		"related docs": captureRelatedDocsHandlerOutput,
		"workflow":     captureStdoutForTest,
	} {
		t.Run(name, func(t *testing.T) {
			original := os.Stdout
			out, err := capture(t, func() error {
				_, _ = io.WriteString(os.Stdout, marker)
				return sentinel
			})
			require.ErrorIs(t, err, sentinel)
			require.Equal(t, marker, out)
			require.Same(t, original, os.Stdout)
		})
	}
}
