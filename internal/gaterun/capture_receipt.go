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
	Version               int                    `json:"version"`
	RunID                 string                 `json:"run_id"`
	EntityKey             string                 `json:"entity_key"`
	EntityType            string                 `json:"entity_type"`
	SessionID             string                 `json:"session_id"`
	Gate                  string                 `json:"gate"`
	SourceStatus          string                 `json:"source_status"`
	SourceRoot            string                 `json:"source_root"`
	CandidateRoot         string                 `json:"candidate_root"`
	SourceCommit          string                 `json:"source_commit"`
	CandidateCommit       string                 `json:"candidate_commit"`
	CandidateTree         string                 `json:"candidate_tree"`
	Baseline              string                 `json:"baseline"`
	PlanDigest            string                 `json:"plan_digest"`
	ScopeDigest           string                 `json:"scope_digest"`
	PathsDigest           string                 `json:"paths_digest"`
	IndexDigest           string                 `json:"index_digest"`
	InventoryDigest       string                 `json:"inventory_digest"`
	UnitsDigest           string                 `json:"units_digest,omitempty"`
	SelectionExplicit     bool                   `json:"selection_explicit,omitempty"`
	PredecessorRun        string                 `json:"predecessor_run,omitempty"`
	PredecessorOperation  string                 `json:"predecessor_operation,omitempty"`
	PredecessorCommit     string                 `json:"predecessor_commit,omitempty"`
	PredecessorTree       string                 `json:"predecessor_tree,omitempty"`
	PredecessorSource     string                 `json:"predecessor_source,omitempty"`
	ComparisonRun         string                 `json:"comparison_run,omitempty"`
	ComparisonOperation   string                 `json:"comparison_operation,omitempty"`
	ComparisonCommit      string                 `json:"comparison_commit,omitempty"`
	ComparisonTree        string                 `json:"comparison_tree,omitempty"`
	ComparisonSource      string                 `json:"comparison_source,omitempty"`
	AdditionalComparisons []CaptureComparisonRef `json:"additional_comparisons,omitempty"`
}

type CaptureComparisonRef struct {
	RunID           string `json:"run_id"`
	OperationDigest string `json:"operation_digest"`
	Commit          string `json:"commit"`
	Tree            string `json:"tree"`
	SourceCommit    string `json:"source_commit"`
}

func (c CaptureReceipt) validate() error {
	if c.UnitsDigest != "" && !coverageHash(c.UnitsDigest, 64) {
		return fmt.Errorf("gaterun: invalid unit manifest digest")
	}
	if !c.validPredecessor() {
		return fmt.Errorf("gaterun: invalid capture predecessor")
	}
	if !c.validComparison() {
		return fmt.Errorf("gaterun: invalid capture comparison")
	}
	if !c.validCaptureIdentity() {
		return fmt.Errorf("gaterun: invalid capture identity")
	}
	return c.validateIdentityHashes()
}

func (c CaptureReceipt) validateIdentityHashes() error {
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
	if err := decodeRetained(data, &receipt); err != nil {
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
	if err := decodeRetained(data, &receipt); err != nil {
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
	return validReceiptChainRef(c.PredecessorRun, c.PredecessorOperation, c.PredecessorCommit, c.PredecessorTree, c.PredecessorSource)
}

func (c CaptureReceipt) validComparison() bool {
	if !validReceiptChainRef(c.ComparisonRun, c.ComparisonOperation, c.ComparisonCommit, c.ComparisonTree, c.ComparisonSource) {
		return false
	}
	if c.ComparisonRun != "" && c.PredecessorRun != "" {
		if c.ComparisonCommit != c.PredecessorCommit || c.ComparisonTree != c.PredecessorTree {
			return false
		}
	}
	return c.validAdditionalComparisons()
}

func (c CaptureReceipt) validAdditionalComparisons() bool {
	if len(c.AdditionalComparisons) > 0 && c.ComparisonRun == "" {
		return false
	}
	for _, ref := range c.AdditionalComparisons {
		if ref.RunID == "" || !validReceiptChainRef(ref.RunID, ref.OperationDigest, ref.Commit, ref.Tree, ref.SourceCommit) {
			return false
		}
	}
	return true
}

func validReceiptChainRef(run, op, commit, tree, src string) bool {
	if run == "" {
		return op == "" && commit == "" && tree == "" && src == ""
	}
	object := func(value string) bool { return coverageHash(value, 40) || coverageHash(value, 64) }
	return coverageHash(op, 64) && object(commit) && object(tree) && object(src)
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
