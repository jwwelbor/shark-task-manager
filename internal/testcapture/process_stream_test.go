package testcapture

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type observedDrain struct {
	io.ReadCloser
	finished bool
}

func (d *observedDrain) Close() error {
	err := d.ReadCloser.Close()
	d.finished = true
	return err
}

func TestCaptureStreamReturnsOutputAndRestoresStdout(t *testing.T) {
	original := os.Stdout
	reader, stop, err := CaptureStream(&os.Stdout, NewDrainingPipe)
	require.NoError(t, err)
	defer stop()

	_, err = io.WriteString(os.Stdout, "capture marker")
	require.NoError(t, err)
	require.NoError(t, stop())
	require.Same(t, original, os.Stdout)
	output, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Equal(t, "capture marker", string(output))
}

func TestCaptureStreamRejectsInvalidInputsBeforeAcquiring(t *testing.T) {
	t.Run("nil stream slot", func(t *testing.T) {
		opened := false
		opener := func() (io.ReadCloser, *os.File, error) {
			opened = true
			return nil, nil, errors.New("pipe opener must not be called")
		}
		reader, stop, err := CaptureStream(nil, opener)
		require.ErrorContains(t, err, "stream slot")
		require.False(t, opened)
		require.Nil(t, reader)
		require.Nil(t, stop)
	})
	t.Run("nil opener", func(t *testing.T) {
		original := os.Stdout
		reader, stop, err := CaptureStream(&os.Stdout, nil)
		require.ErrorContains(t, err, "pipe opener")
		require.Same(t, original, os.Stdout)
		require.Nil(t, reader)
		require.Nil(t, stop)
	})
}

func TestCaptureStreamReleasesDuringAbnormalExit(t *testing.T) {
	const testEnv = "SHARK_TEST_CAPTURE_ABNORMAL"
	if exit := os.Getenv(testEnv); exit != "" {
		checkAbnormalCapture(t, exit)
		return
	}
	for _, exit := range []string{"panic", "goexit"} {
		t.Run(exit, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run", "^TestCaptureStreamReleasesDuringAbnormalExit$")
			cmd.Env = append(os.Environ(), testEnv+"="+exit)
			out, err := cmd.CombinedOutput()
			require.NoError(t, ctx.Err(), "capture cleanup stalled")
			require.NoError(t, err, "%s", out)
		})
	}
}

func checkAbnormalCapture(t *testing.T, exit string) {
	t.Helper()
	original := os.Stdout
	sentinel := errors.New("preserved capture panic")
	reader, writer, err := NewDrainingPipe()
	require.NoError(t, err)
	drain := &observedDrain{ReadCloser: reader}
	open := func() (io.ReadCloser, *os.File, error) { return drain, writer, nil }
	_, stop, err := CaptureStream(&os.Stdout, open)
	require.NoError(t, err)

	outcome := make(chan any, 1)
	go func() {
		defer func() { outcome <- recover() }()
		defer stop()
		if exit == "panic" {
			panic(sentinel)
		}
		runtime.Goexit()
	}()
	value := <-outcome
	restored := os.Stdout == original
	os.Stdout = original
	require.True(t, restored, "cleanup must restore stdout before the abort returns")
	_, err = writer.WriteString("writer must be closed")
	require.ErrorIs(t, err, os.ErrClosed)
	require.True(t, drain.finished, "cleanup must finish draining before the abort returns")
	if exit == "panic" {
		require.Same(t, sentinel, value)
	} else {
		require.Nil(t, value)
	}
}
