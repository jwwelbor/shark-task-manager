package gaterun

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
)

// CaptureReceipt is created by the parent before dispatch. Result identity is
// bound later by the independently parent-authored review coverage receipt.
type CaptureReceipt struct {
	Version              int    `json:"version"`
	RunID                string `json:"run_id"`
	EntityKey            string `json:"entity_key"`
	EntityType           string `json:"entity_type"`
	SessionID            string `json:"session_id"`
	Gate                 string `json:"gate"`
	SourceStatus         string `json:"source_status"`
	SourceRoot           string `json:"source_root"`
	CandidateRoot        string `json:"candidate_root"`
	SourceCommit         string `json:"source_commit"`
	CandidateCommit      string `json:"candidate_commit"`
	CandidateTree        string `json:"candidate_tree"`
	Baseline             string `json:"baseline"`
	PlanDigest           string `json:"plan_digest"`
	ScopeDigest          string `json:"scope_digest"`
	PathsDigest          string `json:"paths_digest"`
	IndexDigest          string `json:"index_digest"`
	InventoryDigest      string `json:"inventory_digest"`
	UnitsDigest          string `json:"units_digest,omitempty"`
	SelectionExplicit    bool   `json:"selection_explicit,omitempty"`
	PredecessorRun       string `json:"predecessor_run,omitempty"`
	PredecessorOperation string `json:"predecessor_operation,omitempty"`
	PredecessorCommit    string `json:"predecessor_commit,omitempty"`
	PredecessorTree      string `json:"predecessor_tree,omitempty"`
	PredecessorSource    string `json:"predecessor_source,omitempty"`
}

func (c CaptureReceipt) validate() error {
	if c.UnitsDigest != "" && !coverageHash(c.UnitsDigest, 64) {
		return fmt.Errorf("gaterun: invalid unit manifest digest")
	}
	if !c.validPredecessor() {
		return fmt.Errorf("gaterun: invalid capture predecessor")
	}
	if !c.validCaptureIdentity() {
		return fmt.Errorf("gaterun: invalid capture identity")
	}
	for _, h := range []string{c.SourceCommit, c.CandidateCommit, c.CandidateTree, c.Baseline} {
		if !coverageHash(h, 40) && !coverageHash(h, 64) {
			return fmt.Errorf("gaterun: invalid capture Git identity")
		}
	}
	for _, h := range []string{c.PlanDigest, c.ScopeDigest, c.PathsDigest, c.IndexDigest, c.InventoryDigest} {
		if !coverageHash(h, 64) {
			return fmt.Errorf("gaterun: invalid capture digest")
		}
	}
	return nil
}

func CreateCaptureReceipt(dir string, receipt CaptureReceipt) (bool, error) {
	if err := receipt.validate(); err != nil {
		return false, err
	}
	data, err := json.Marshal(receipt)
	if err != nil {
		return false, err
	}
	return createOnceSidecar(dir, "capture-receipt.json", ".capture-receipt-", data)
}

func ReadCaptureReceipt(dir string) (*CaptureReceipt, bool, error) {
	data, exists, err := readOnceSidecar(dir, "capture-receipt.json")
	if err != nil || !exists {
		return nil, exists, err
	}
	var receipt CaptureReceipt
	if err := json.Unmarshal(data, &receipt); err != nil {
		return nil, true, err
	}
	if err := receipt.validate(); err != nil {
		return nil, true, err
	}
	return &receipt, true, nil
}

// CaptureReceiptDigest verifies and hashes the retained parent sidecar bytes.
func CaptureReceiptDigest(dir string) (string, bool, error) {
	data, exists, err := readOnceSidecar(dir, "capture-receipt.json")
	if err != nil || !exists {
		return "", exists, err
	}
	var receipt CaptureReceipt
	if err := json.Unmarshal(data, &receipt); err != nil {
		return "", true, err
	}
	if err := receipt.validate(); err != nil {
		return "", true, err
	}
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum), true, nil
}

func (c CaptureReceipt) validCaptureIdentity() bool {
	return c.Version == 1 && c.RunID != "" && c.EntityKey != "" && c.EntityType == "bug" && c.SessionID != "" && c.Gate == "code_review" && c.SourceStatus != "" && filepath.IsAbs(c.SourceRoot) && filepath.IsAbs(c.CandidateRoot)
}

// CreateCapturePaths retains the parent-validated original JSON selection.
func CreateCapturePaths(dir string, data []byte) (bool, error) {
	return createOnceSidecar(dir, "capture-paths.json", ".capture-paths-", data)
}

func ReadCapturePaths(dir string) ([]byte, bool, error) {
	return readOnceSidecar(dir, "capture-paths.json")
}

// CreateCaptureScope retains the exact parent-produced review scope bytes.
func CreateCaptureScope(dir string, data []byte) (bool, error) {
	return createOnceSidecar(dir, "capture-scope.json", ".capture-scope-", data)
}

func ReadCaptureScope(dir string) ([]byte, bool, error) {
	return readOnceSidecar(dir, "capture-scope.json")
}

func (c CaptureReceipt) validPredecessor() bool {
	if c.PredecessorRun == "" {
		return c.PredecessorOperation == "" && c.PredecessorCommit == "" && c.PredecessorTree == "" && c.PredecessorSource == ""
	}
	object := func(value string) bool { return coverageHash(value, 40) || coverageHash(value, 64) }
	return coverageHash(c.PredecessorOperation, 64) && object(c.PredecessorCommit) && object(c.PredecessorTree) && object(c.PredecessorSource)
}

func CreateCaptureUnits(dir string, data []byte) (bool, error) {
	return createOnceSidecar(dir, "capture-units.json", ".capture-units-", data)
}

func ReadCaptureUnits(dir string) ([]byte, bool, error) {
	return readOnceSidecar(dir, "capture-units.json")
}

func CreateCaptureSource(dir string, data []byte) (bool, error) {
	return createOnceSidecar(dir, "capture-source.json", ".capture-source-", data)
}

func ReadCaptureSource(dir string) ([]byte, bool, error) {
	return readOnceSidecar(dir, "capture-source.json")
}
