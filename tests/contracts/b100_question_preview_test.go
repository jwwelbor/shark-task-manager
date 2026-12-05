package contracts

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB100QuestionPlanAndNextRejectReservedTarget(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	path := filepath.Join(c.dir, "shark-data/workflow/question.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	text := string(data)
	openStart := strings.Index(text, "  open:\n")
	answerStart := strings.Index(text, "  answering:\n")
	require.True(t, openStart >= 0 && answerStart > openStart)
	open := text[openStart:answerStart]
	open = strings.Replace(open, "action: spawn_agent", "action: advance_status", 1)
	open = strings.Replace(open, "pass: answering", "pass: ready_for_resolution", 1)
	require.NoError(t, os.WriteFile(path, []byte(text[:openStart]+open+text[answerStart:]), 0o600))
	c.success(t, "question", "create", "Question", "--summary", "Question summary", "--requester", "owner")
	c.success(t, "question", "configure-workflow", "Q001", "--resolution-owner", "owner", "--responder", "alice")
	db, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var beforeStatus, beforeContext string
	require.NoError(t, db.QueryRow("SELECT status, context_data FROM questions WHERE key='Q001'").Scan(&beforeStatus, &beforeContext))
	before := c.historyFor(t, "Q001")
	beforeNotes, beforeLedger := b100QuestionSideEffects(t, db)
	for _, command := range []string{"plan", "next"} {
		out, stderr, err := c.command(t, command, "Q001")
		require.Error(t, err, "%s %s", out, stderr)
		require.Contains(t, string(out)+stderr, "use the Question workflow commands (respond/resolve/withdraw/supersede)")
		var status, state string
		require.NoError(t, db.QueryRow("SELECT status, context_data FROM questions WHERE key='Q001'").Scan(&status, &state))
		require.Equal(t, beforeStatus, status)
		require.Equal(t, beforeContext, state)
		require.Equal(t, before, c.historyFor(t, "Q001"))
		notes, ledger := b100QuestionSideEffects(t, db)
		require.Equal(t, beforeNotes, notes)
		require.Equal(t, beforeLedger, ledger)
	}
}

func TestB100QuestionAllowedTargetStillSelectsResponder(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	path := filepath.Join(c.dir, "shark-data/workflow/question.yaml")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	text := string(data)
	openStart, answerStart := strings.Index(text, "  open:\n"), strings.Index(text, "  answering:\n")
	require.True(t, openStart >= 0 && answerStart > openStart)
	open := strings.Replace(text[openStart:answerStart], "action: spawn_agent", "action: advance_status", 1)
	require.NoError(t, os.WriteFile(path, []byte(text[:openStart]+open+text[answerStart:]), 0o600))
	c.success(t, "question", "create", "Question", "--summary", "Question summary", "--requester", "owner")
	c.success(t, "question", "configure-workflow", "Q001", "--resolution-owner", "owner", "--responder", "alice")
	before := c.historyFor(t, "Q001")
	out, stderr, err := c.command(t, "plan", "Q001")
	require.NoError(t, err, "%s %s", out, stderr)
	require.Contains(t, string(out), "answering")
	require.Contains(t, string(out), "alice")
	require.Equal(t, before, c.historyFor(t, "Q001"))
	out, stderr, err = c.command(t, "next", "Q001")
	require.NoError(t, err, "%s %s", out, stderr)
	require.Contains(t, string(out), "alice")
}

func b100QuestionSideEffects(t *testing.T, db *sql.DB) (int, int) {
	t.Helper()
	var notes, ledger int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM entity_notes WHERE entity_type='question' AND entity_id=(SELECT id FROM questions WHERE key='Q001')").Scan(&notes))
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM advance_guard_consumptions").Scan(&ledger))
	return notes, ledger
}
