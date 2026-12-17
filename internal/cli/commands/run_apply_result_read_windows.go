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
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("stat opened %s: %w", path, err)
	}
	if !fi.Mode().IsRegular() || !os.SameFile(info, fi) {
		_ = f.Close()
		return nil, &UnsafePathError{Path: path, Reason: "file changed or is not regular after open"}
	}
	return f, nil
}
