package gaterun

import (
	"context"
	"fmt"
	"os"
	"time"
)

// A descriptor lock is released by the OS if the owning CLI exits mid-flight.
func lockCheckoutFile(ctx context.Context, dir string) (*os.File, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	file, err := root.OpenFile("registration.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := waitForCheckoutLock(ctx, file); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

func waitForCheckoutLock(ctx context.Context, file *os.File) error {
	ctx, cancel := context.WithTimeout(ctx, DefaultLockTimeout)
	defer cancel()
	ticker := time.NewTicker(lockPollInterval)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("wait for checkout registration lock: %w", err)
		}
		held, err := tryCheckoutLock(file)
		if err != nil || held {
			return err
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
		}
	}
}
