package commands

import (
	"errors"
	"fmt"
	"io"
)

// errSizeLimitExceeded marks a regular file whose content exceeds maxBytes.
var errSizeLimitExceeded = errors.New("file exceeds size limit")

// UnsafePathError reports that a supplied file path is a symlink or non-regular file.
type UnsafePathError struct {
	Path   string
	Reason string
}

func (e *UnsafePathError) Error() string {
	return fmt.Sprintf("unsafe path %s: %s", e.Path, e.Reason)
}

// ReadBoundedRegularFile reads path after verifying it is a regular (non-symlink)
// file and bounding the read at maxBytes+1 bytes so oversized or special files
// are rejected rather than exhausting memory or blocking.
func ReadBoundedRegularFile(path string, maxBytes int) ([]byte, error) {
	f, err := openRegularNoFollow(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if len(data) > maxBytes {
		return nil, fmt.Errorf("%w: %s exceeds the %d byte bound", errSizeLimitExceeded, path, maxBytes)
	}
	return data, nil
}
