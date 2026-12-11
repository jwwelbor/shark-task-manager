package contracts

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/stretchr/testify/require"
)

func tc004CheckCapturedReceiptIntegrity(t *testing.T, f *bugPlanApprovalFixture, firstDir, secondDir, result, workdir, session string) {
	t.Helper()
	path := filepath.Join(firstDir, "review-coverage.json")
	original, err := os.ReadFile(path)
	require.NoError(t, err)
	foreign, err := os.ReadFile(filepath.Join(secondDir, "review-coverage.json"))
	require.NoError(t, err)
	var record map[string]any
	require.NoError(t, json.Unmarshal(original, &record))
	record["operation_digest"] = strings.Repeat("0", 64)
	mismatch, err := json.Marshal(record)
	require.NoError(t, err)
	// TC-001: same decoded record, two spellings of one member.
	alias, err := json.Marshal(record["run_id"])
	require.NoError(t, err)
	ambiguous := []byte(strings.TrimSuffix(string(original), "}") + `,"RUN_ID":` + string(alias) + "}")
	for _, item := range []struct {
		name string
		data []byte
	}{{"missing", nil}, {"corrupt", []byte("{")}, {"mismatch", mismatch}, {"foreign", foreign}, {"ambiguous", ambiguous}} {
		if item.data == nil {
			require.NoError(t, os.Remove(path))
		} else {
			require.NoError(t, os.WriteFile(path, item.data, 0600))
		}
		tc004RejectQA(t, f, result, workdir, session, "qa-receipt-"+item.name, "receipt")
		require.NoError(t, os.WriteFile(path, original, 0600))
	}
	tc004CheckCapturedStateAndResult(t, f, firstDir, result, workdir, session)
}

func tc004CheckCapturedStateAndResult(t *testing.T, f *bugPlanApprovalFixture, dir, result, workdir, session string) {
	t.Helper()
	state, exists, err := gaterun.LoadOperationState(dir)
	require.NoError(t, err)
	require.True(t, exists)
	state.PersistenceState = gaterun.PersistenceStateComplete
	require.NoError(t, state.Save(dir))
	tc004RejectQA(t, f, result, workdir, session, "qa-unapplied", "operation")
	state.PersistenceState = gaterun.PersistenceStateTransitioned
	require.NoError(t, state.Save(dir))
	path := filepath.Join(dir, "result.json")
	original, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, []byte("{"), 0600))
	tc004RejectQA(t, f, result, workdir, session, "qa-result-corrupt", "result")
	require.NoError(t, os.WriteFile(path, original, 0600))
	tc004CheckCapturedHistory(t, f, dir, result, workdir, session, state.OperationDigest)
}

func tc004CheckCapturedHistory(t *testing.T, f *bugPlanApprovalFixture, dir, result, workdir, session, digest string) {
	t.Helper()
	database, err := db.InitDB(f.dbPath)
	require.NoError(t, err)
	defer database.Close()
	bound := gatepersist.BoundTransitionReason("code_review", "fail", filepath.Base(dir), digest)
	plain := "gate code_review outcome fail"
	changed, err := database.ExecContext(context.Background(), "UPDATE entity_history SET notes=? WHERE notes=?", plain, bound)
	require.NoError(t, err)
	n, err := changed.RowsAffected()
	require.NoError(t, err)
	require.EqualValues(t, 1, n)
	tc004RejectQA(t, f, result, workdir, session, "qa-unbound-history", "receipt")
	_, err = database.ExecContext(context.Background(), "UPDATE entity_history SET notes=? WHERE notes=?", bound, plain)
	require.NoError(t, err)
	// TC-001: reason, run and digest stay intact; only the destination is wrong.
	_, err = database.ExecContext(context.Background(), "UPDATE entity_history SET to_status='qa' WHERE notes=?", bound)
	require.NoError(t, err)
	tc004RejectQA(t, f, result, workdir, session, "qa-wrong-destination", "receipt")
	_, err = database.ExecContext(context.Background(), "UPDATE entity_history SET to_status='development' WHERE notes=?", bound)
	require.NoError(t, err)
}

func tc004RejectQA(t *testing.T, f *bugPlanApprovalFixture, result, workdir, session, run, want string) {
	t.Helper()
	cmd := exec.Command(f.binary, "run", "B001", "--apply-result", result, "--run-id", run, "--session", session, "--workdir", workdir, "--db", f.dbPath, "--json")
	cmd.Dir = f.project
	out, err := cmd.CombinedOutput()
	require.Error(t, err, string(out))
	require.Contains(t, strings.ToLower(string(out)), want)
}
