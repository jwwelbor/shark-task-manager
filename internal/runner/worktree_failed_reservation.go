package runner

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/fileops"
)

// cleanupFailedReservation only removes an empty directory whose identity is
// the original reservation and when no Git registration was added. A moved
// replacement is restored without replacing any concurrently occupied path.
func cleanupFailedReservation(path, common string, before map[string]bool, reservation *os.Root, identity os.FileInfo) error {
	return cleanupFailedReservationWithRename(path, common, before, reservation, identity, fileops.RenameExclusive)
}

func cleanupFailedReservationWithRename(path, common string, before map[string]bool, reservation *os.Root, identity os.FileInfo, rename func(string, string) error) error {
	after, registrationErr := worktreeRegistrations(common)
	closeErr := reservation.Close()
	if registrationErr != nil || closeErr != nil {
		return fmt.Errorf("reservation retained at %s: %w", path, errors.Join(registrationErr, closeErr))
	}
	if !maps.Equal(before, after) {
		return fmt.Errorf("worktree registrations changed; reservation retained at %s", path)
	}
	dir, err := os.MkdirTemp(filepath.Dir(path), ".shark-failed-create-")
	if err != nil {
		return fmt.Errorf("reservation retained at %s: create quarantine: %w", path, err)
	}
	defer func() { _ = os.Remove(dir) }() // Only an empty private directory is removed.
	private := filepath.Join(dir, "reservation")
	if err := rename(path, private); err != nil {
		return fmt.Errorf("quarantine reservation %s: %w", path, err)
	}
	if err := removeOriginalEmptyReservation(private, identity); err != nil {
		if restoreErr := rename(private, path); restoreErr != nil {
			return errors.Join(err, fmt.Errorf("reservation retained at %s: %w", private, restoreErr))
		}
		return fmt.Errorf("reservation retained at %s: %w", path, err)
	}
	return nil
}

func removeOriginalEmptyReservation(path string, identity os.FileInfo) error {
	current, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !current.IsDir() || !os.SameFile(identity, current) {
		return fmt.Errorf("reservation identity changed")
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("reservation not empty or cannot be removed: %w", err)
	}
	return nil
}
