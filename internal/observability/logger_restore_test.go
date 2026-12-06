package observability

import (
	"bytes"
	"io"
	"log"
	"log/slog"
	"os"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/testcapture"
	"github.com/stretchr/testify/require"
)

func TestInitLoggerRestoresStandardWriterAndFlagsAfterCapture(t *testing.T) {
	defer testcapture.SaveLoggerState()()
	var standardOutput, priorSlogOutput bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&priorSlogOutput, nil))
	slog.SetDefault(logger)
	log.SetOutput(&standardOutput)
	log.SetFlags(log.Lshortfile)

	restoreLogger := testcapture.SaveLoggerState()
	reader, stop, err := testcapture.CaptureStream(&os.Stderr, testcapture.NewDrainingPipe)
	require.NoError(t, err)
	defer stop()

	InitLogger(config.ObservabilityConfig{Enabled: true, LogFormat: "text"})
	log.Print("during the active capture")
	require.NoError(t, stop())
	restoreLogger()
	log.Print("after the capture closes")

	require.Same(t, logger, slog.Default())
	require.Same(t, &standardOutput, log.Writer())
	require.Equal(t, log.Lshortfile, log.Flags())
	require.Regexp(t, `^logger_restore_test\.go:[0-9]+: after the capture closes\n$`, standardOutput.String())
	data, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Contains(t, string(data), "during the active capture")
	require.NotContains(t, string(data), "after the capture closes")
	require.Empty(t, priorSlogOutput.String())
}
