package gaterun

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// A retained record that decodes to the same value under two spellings is
// still ambiguous evidence, so every retained reader refuses it.
func TestTC001RetainedReadersRejectEquivalentMemberSpellings(t *testing.T) {
	for _, tc := range []struct {
		name, file, body string
		read             func(dir string) error
	}{
		{"coverage", "review-coverage.json", `{"run_id":"a","RUN_ID":"a"}`, func(dir string) error { _, _, err := ReadReviewCoverage(dir); return err }},
		{"capture", "capture-receipt.json", `{"run_id":"a","RUN_ID":"a"}`, func(dir string) error { _, _, err := ReadCaptureReceipt(dir); return err }},
		{"capture digest", "capture-receipt.json", `{"run_id":"a","RUN_ID":"a"}`, func(dir string) error { _, _, err := CaptureReceiptDigest(dir); return err }},
		{"identity", identityFileName, `{"run_id":"a","RUN_ID":"a"}`, func(dir string) error { _, _, err := ReadIdentity(dir); return err }},
		{"state", operationStateFileName, `{"run_id":"a","RUN_ID":"a"}`, func(dir string) error { _, _, err := LoadOperationState(dir); return err }},
		{"checkout owner", checkoutOwnerFile, `{"path":"/a","Path":"/a"}`, func(dir string) error { _, _, err := (&CheckoutRuns{dir: dir}).Owner(); return err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, err := RunDir(t.TempDir(), "run-ambiguous")
			require.NoError(t, err)
			require.NoError(t, os.MkdirAll(dir, 0700))
			require.NoError(t, os.WriteFile(filepath.Join(dir, tc.file), []byte(tc.body), 0600))
			require.ErrorContains(t, tc.read(dir), "JSON member")
		})
	}
}

func TestTC003OperationDigestRejectsCollapsibleMembers(t *testing.T) {
	_, err := ComputeOperationDigest("B001", "bug", "qa", "qa", []byte(`{"kind":"final","kind":"progress"}`))
	require.ErrorContains(t, err, "JSON member")
}
