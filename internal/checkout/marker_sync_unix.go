//go:build !windows

package checkout

import (
	"errors"
	"fmt"
	"os"
)

func syncMarkerDirectory(admin *os.Root) (err error) {
	dir, err := admin.Open(".")
	if err != nil {
		return fmt.Errorf("open marker directory: %w", err)
	}
	defer func() { err = errors.Join(err, dir.Close()) }()
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("sync marker directory: %w", err)
	}
	return nil
}
