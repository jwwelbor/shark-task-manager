package contracts

import (
	"bytes"
	"sync"
)

// b091LockedWriter serializes the writes of the stdout and stderr copiers into
// one combined buffer.
type b091LockedWriter struct {
	mu     sync.Mutex
	buffer *bytes.Buffer
}

func (w *b091LockedWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buffer.Write(data)
}

type b091Tee struct {
	first  *bytes.Buffer
	second *b091LockedWriter
}

func (w *b091Tee) Write(data []byte) (int, error) {
	if n, err := w.first.Write(data); err != nil {
		return n, err
	}
	return w.second.Write(data)
}
