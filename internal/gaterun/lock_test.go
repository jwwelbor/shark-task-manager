package gaterun

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestCheckoutLock_RejectsSymlinkedRunDirectory(t *testing.T) {
	dir := newRunDir(t)
	runsDir := filepath.Dir(dir)
	attacker := t.TempDir()
	if err := os.Rename(dir, filepath.Join(runsDir, "run-1-real")); err != nil {
		t.Fatalf("move run directory: %v", err)
	}
	if err := os.Symlink(attacker, dir); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	_, err := openCheckoutLockFile(dir, "registration.lock")
	if err == nil {
		t.Fatal("open lock through replaced run directory: want error, got nil")
	}
	if _, statErr := os.Stat(filepath.Join(attacker, "registration.lock")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("attacker lock file stat error = %v, want not-exist", statErr)
	}
}

func TestRunLock_ExcludesConcurrentHolders(t *testing.T) {
	dir := newRunDir(t)

	lock, err := AcquireRunLock(dir, time.Second)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}

	acquired := make(chan struct{})
	go func() {
		l2, err := AcquireRunLock(dir, 5*time.Second)
		if err != nil {
			t.Errorf("second acquire: %v", err)
			return
		}
		close(acquired)
		_ = l2.Release()
	}()

	select {
	case <-acquired:
		t.Fatal("second acquire succeeded while first lock was still held")
	case <-time.After(100 * time.Millisecond):
		// expected: still blocked
	}

	if err := lock.Release(); err != nil {
		t.Fatalf("release: %v", err)
	}

	select {
	case <-acquired:
		// expected: second acquire now succeeds
	case <-time.After(2 * time.Second):
		t.Fatal("second acquire did not succeed after release")
	}
}

func TestRunLock_TimesOutWhenHeld(t *testing.T) {
	dir := newRunDir(t)
	lock, err := AcquireRunLock(dir, time.Second)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer lock.Release()

	_, err = AcquireRunLock(dir, 50*time.Millisecond)
	if err == nil {
		t.Fatal("second acquire with short timeout: want error, got nil")
	}
}

func TestRunLock_ReleaseAllowsReacquire(t *testing.T) {
	dir := newRunDir(t)
	lock, err := AcquireRunLock(dir, time.Second)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if err := lock.Release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	lock2, err := AcquireRunLock(dir, time.Second)
	if err != nil {
		t.Fatalf("reacquire after release: %v", err)
	}
	_ = lock2.Release()
}

func TestRunLock_ReleaseRefusesToUnlinkReplacedLockFile(t *testing.T) {
	dir := newRunDir(t)

	lock, err := AcquireRunLock(dir, time.Second)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}

	// Simulate the narrow TD-186 window: an operator decides lock is stale
	// and removes it, then a second holder acquires a fresh lock file of the
	// same name, before the original (merely hung, not crashed) holder's
	// Release finally fires.
	dh, err := openRunDirNoFollow(dir)
	if err != nil {
		t.Fatalf("open run dir: %v", err)
	}
	if err := removeAt(dh, lockFileName); err != nil {
		t.Fatalf("simulate operator removing stale lock: %v", err)
	}
	replacement, err := createExclAt(dh, lockFileName, 0o600)
	if err != nil {
		t.Fatalf("simulate second holder acquiring lock: %v", err)
	}
	_ = replacement.Close()
	_ = dh.Close()

	// The original holder's Release must detect the identity mismatch and
	// refuse to unlink — not silently delete the second holder's lock file.
	if err := lock.Release(); err == nil {
		t.Fatal("release after replacement: want error, got nil")
	}

	dh2, err := openRunDirNoFollow(dir)
	if err != nil {
		t.Fatalf("open run dir after release: %v", err)
	}
	defer func() { _ = dh2.Close() }()
	exists, _, _, err := existingTargetKindAt(dh2, lockFileName)
	if err != nil {
		t.Fatalf("stat lock file after release: %v", err)
	}
	if !exists {
		t.Fatal("the second holder's lock file was unlinked by the first holder's stale Release")
	}
}

func TestRunLock_SerializesManyGoroutines(t *testing.T) {
	dir := newRunDir(t)
	const n = 8
	var mu sync.Mutex
	var order []int
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			l, err := AcquireRunLock(dir, 5*time.Second)
			if err != nil {
				t.Errorf("goroutine %d acquire: %v", i, err)
				return
			}
			mu.Lock()
			order = append(order, i)
			mu.Unlock()
			time.Sleep(2 * time.Millisecond)
			_ = l.Release()
		}(i)
	}
	wg.Wait()
	if len(order) != n {
		t.Fatalf("len(order) = %d, want %d", len(order), n)
	}
}
