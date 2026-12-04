package commands

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/jwwelbor/shark-task-manager/internal/testcapture"
)

func captureCommandStreams(open testcapture.PipeOpener, run func() error) (stdout, stderr string, runErr, captureErr error) {
	out, stopOut, err := testcapture.CaptureStream(&os.Stdout, open)
	if err != nil {
		return "", "", nil, fmt.Errorf("stdout pipe: %w", err)
	}
	defer stopOut()

	errOut, stopErr, err := testcapture.CaptureStream(&os.Stderr, open)
	if err != nil {
		return "", "", nil, fmt.Errorf("stderr pipe: %w", err)
	}
	defer stopErr()

	runErr = run()
	closeOutErr := stopOut()
	closeErrErr := stopErr()
	outBytes, readOutErr := io.ReadAll(out)
	errBytes, readErrErr := io.ReadAll(errOut)
	captureErr = errors.Join(closeOutErr, closeErrErr, readOutErr, readErrErr)
	return string(outBytes), string(errBytes), runErr, captureErr
}
