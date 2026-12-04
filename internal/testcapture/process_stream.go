package testcapture

import (
	"errors"
	"io"
	"os"
	"sync"
)

// PipeOpener creates the draining reader and its matching writer. A successful
// opener must return both a valid reader and a valid writer.
type PipeOpener func() (io.ReadCloser, *os.File, error)

// CaptureStream redirects a process stream until stop restores it and waits
// for the pipe drain to finish. Defer stop immediately after a successful
// call, and call it again before inspecting the captured output. Callers
// must serialize captures of process streams.
func CaptureStream(stream **os.File, openPipe PipeOpener) (reader io.ReadCloser, stop func() error, err error) {
	if stream == nil {
		return nil, nil, errors.New("capture requires a non-nil stream slot")
	}
	if openPipe == nil {
		return nil, nil, errors.New("capture requires a non-nil pipe opener")
	}
	reader, writer, err := openPipe()
	if err != nil {
		return nil, nil, err
	}

	original := *stream
	*stream = writer
	stop = sync.OnceValue(func() error {
		*stream = original
		writeErr := writer.Close()
		return errors.Join(writeErr, reader.Close())
	})
	return reader, stop, nil
}
