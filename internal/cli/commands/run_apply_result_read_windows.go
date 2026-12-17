//go:build windows

package commands

import (
	"fmt"
	"os"
)

func openRegularNoFollow(path string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("lstat %s: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, &UnsafePathError{Path: path, Reason: "refusing to follow symlink"}
	}
	if !info.Mode().IsRegular() {
		return nil, &UnsafePathError{Path: path, Reason: "target is not a regular file"}
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return f, nil
}
