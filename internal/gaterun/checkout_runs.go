package gaterun

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/checkout"
)

const checkoutDependencyPrefix = "depends-"
const checkoutOwnerFile = "created-owner.json"

// CheckoutRuns serializes acceptance and removal for one registration.
type CheckoutRuns struct {
	projectRoot, dir string
	binding          checkout.Binding
	lock             *os.File
}

// LockCheckoutRuns uses the parent project and registration as the shared key.
func LockCheckoutRuns(ctx context.Context, projectRoot string, binding checkout.Binding) (*CheckoutRuns, error) {
	key := sha256.Sum256([]byte(binding.GitDir + "\x00" + binding.Marker))
	dir, err := RunDir(projectRoot, fmt.Sprintf("checkout-%x", key))
	if err != nil {
		return nil, err
	}
	lock, err := lockCheckoutFile(ctx, dir)
	if err != nil {
		return nil, err
	}
	return &CheckoutRuns{projectRoot: projectRoot, dir: dir, binding: binding, lock: lock}, nil
}

func (r *CheckoutRuns) Close() error { return r.lock.Close() }

const checkoutCreatorLock = "creator.lock"

// HoldCreator keeps resume from retiring the checkout while the invocation
// can still dispatch stages. Closing it or exiting the process releases it.
// Callers acquire it while holding the registration lock.
func (r *CheckoutRuns) HoldCreator() (*os.File, error) {
	file, err := openCheckoutLockFile(r.dir, checkoutCreatorLock)
	if err != nil {
		return nil, err
	}
	held, err := tryCheckoutLock(file)
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !held {
		_ = file.Close()
		return nil, fmt.Errorf("checkout creator lock already held")
	}
	return file, nil
}

// CreatorActive must be checked while holding the registration lock.
func (r *CheckoutRuns) CreatorActive() (bool, error) {
	file, err := openCheckoutLockFile(r.dir, checkoutCreatorLock)
	if err != nil {
		return false, err
	}
	defer func() { _ = file.Close() }()
	held, err := tryCheckoutLock(file)
	return !held, err
}

// Track records a potential dependency before its result can be accepted.
// Entries with no result bytes do not prevent cleanup.
func (r *CheckoutRuns) Track(runID string) error {
	if err := ValidateRunID(runID); err != nil {
		return err
	}
	_, err := createOnceSidecar(r.dir, checkoutDependencyPrefix+runID, ".checkout-dependency-", []byte(runID))
	return err
}

// Pending returns a dependent run whose transition remains outstanding.
func (r *CheckoutRuns) Pending() (string, error) {
	dir, err := openRunDirNoFollow(r.dir)
	if err != nil {
		return "", err
	}
	defer func() { _ = dir.Close() }()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		runID, ok := strings.CutPrefix(entry.Name(), checkoutDependencyPrefix)
		if !ok {
			continue
		}
		pending, err := r.isPending(runID)
		if err != nil || pending {
			return runID, err
		}
	}
	return "", nil
}

func (r *CheckoutRuns) isPending(runID string) (bool, error) {
	dir, err := RunDir(r.projectRoot, runID)
	if err != nil {
		return false, err
	}
	result, accepted, err := ReadResult(dir)
	if err != nil || !accepted {
		return false, err
	}
	identity, pending, err := validatedCheckoutRun(dir, runID, result)
	if err != nil {
		return false, err
	}
	binding, err := checkout.Decode(identity.EvidenceRoot)
	if err != nil || binding == nil {
		return false, fmt.Errorf("accepted run %s has uncertain checkout binding", runID)
	}
	if binding.GitDir != r.binding.GitDir || binding.Marker != r.binding.Marker {
		return false, nil // Another registration won this run identity.
	}
	return pending, nil
}

func verifyCheckoutRunIdentity(runID string, identity *RunIdentity, result []byte) error {
	if identity.RunID != runID || identity.EntityKey == "" || identity.EntityType == "" || identity.SourceStatus == "" || identity.Gate == "" {
		return fmt.Errorf("accepted run %s has incomplete identity", runID)
	}
	digest, err := ComputeBoundOperationDigest(identity.EntityKey, identity.EntityType, identity.SourceStatus, identity.Gate, result, identity.PlanRoot, identity.PlanCommit, identity.PlanBlob)
	if err == nil {
		digest, err = BindSelectedCheckout(digest, identity.EvidenceRoot)
	}
	if err != nil || digest != identity.OperationDigest {
		return fmt.Errorf("accepted run %s has uncertain operation digest", runID)
	}
	return nil
}

// A readable result with no initialized state remains pending.
func checkoutRunPending(dir, runID string, identity *RunIdentity) (bool, error) {
	state, found, err := LoadOperationState(dir)
	if err != nil || !found {
		return true, err
	}
	if state.RunID != runID || state.EntityKey != identity.EntityKey || state.EntityType != identity.EntityType || state.SourceStatus != identity.SourceStatus || state.Gate != identity.Gate || state.OperationDigest != identity.OperationDigest {
		return false, fmt.Errorf("accepted run %s has uncertain operation state", runID)
	}
	action, err := ClassifyPersistenceState(state.PersistenceState)
	return action != ResumeActionAlreadyTransitioned, err
}

// CheckoutOwner identifies a Shark-created and retained registration.
type CheckoutOwner struct {
	Path       string `json:"path"`
	StageRunID string `json:"stage_run_id,omitempty"`
}

func (r *CheckoutRuns) RecordOwner(owner CheckoutOwner) error {
	existing, found, err := r.Owner()
	if err != nil {
		return err
	}
	if found && existing.Path == owner.Path {
		return nil
	}
	raw, err := json.Marshal(owner)
	if err != nil {
		return err
	}
	_, err = createOnceSidecar(r.dir, checkoutOwnerFile, ".checkout-owner-", raw)
	return err
}

func (r *CheckoutRuns) Owner() (CheckoutOwner, bool, error) {
	raw, found, err := readOnceSidecar(r.dir, checkoutOwnerFile)
	if err != nil || !found {
		return CheckoutOwner{}, found, err
	}
	var owner CheckoutOwner
	if err := decodeRetained(raw, &owner); err != nil {
		return CheckoutOwner{}, false, fmt.Errorf("invalid checkout ownership record: %w", err)
	}
	if owner.Path == "" {
		return CheckoutOwner{}, false, fmt.Errorf("invalid checkout ownership record")
	}
	return owner, true, nil
}

func (r *CheckoutRuns) ClearOwner() error {
	dir, err := openRunDirNoFollow(r.dir)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	if err := removeAt(dir, checkoutOwnerFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func validatedCheckoutRun(dir, runID string, result []byte) (*RunIdentity, bool, error) {
	identity, found, err := ReadIdentity(dir)
	if err != nil || !found {
		return nil, false, fmt.Errorf("accepted run %s has uncertain checkout identity", runID)
	}
	if err := verifyCheckoutRunIdentity(runID, identity, result); err != nil {
		return nil, false, err
	}
	pending, err := checkoutRunPending(dir, runID, identity)
	if err != nil {
		return nil, false, err
	}
	return identity, pending, nil
}
