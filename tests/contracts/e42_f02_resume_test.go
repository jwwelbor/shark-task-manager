package contracts

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

// shrinkingFrom returns a review failure with blockers b0..b(n-1) followed by
// a development pass: one rework whose open set shrinks as n falls.
func shrinkingFrom(n int) []string {
	blockers := make([]string, 0, n)
	for b := 0; b < n; b++ {
		blockers = append(blockers, fmt.Sprintf("b%d", b))
	}
	return []string{gateReply("fail", blockers...), gateReply("pass")}
}

// sharkFails runs the real CLI and returns its output, requiring a failure.
func (f reworkStopFixture) sharkFails(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command(f.binary, append(args, "--db", f.db)...)
	cmd.Dir = f.project
	out, err := cmd.CombinedOutput()
	require.Error(t, err, string(out))
	return string(out)
}

// TestTC005HumanResumeResetsOnlyWithReason pins AC-005 for bug and tech debt:
// only `shark status resume --reason` resets the rework window. Release and
// re-claim, a workflow edit, generic notes and forged marker metadata do not;
// a post-resume result begins a new window that the ceiling still governs.
func TestTC005HumanResumeResetsOnlyWithReason(t *testing.T) {
	binary := buildReworkStopBinary(t)
	for name, entity := range map[string]reworkStopEntity{"bug": reworkStopBug, "tech-debt": reworkStopTechDebt} {
		t.Run("TC-005 "+name, func(t *testing.T) { runTC005(t, binary, entity) })
	}
}

func TestTC005ResumeRejectsWhenLiveStatusNoLongerMatchesPause(t *testing.T) {
	binary := buildReworkStopBinary(t)
	f := newReworkStopEntityFixture(t, binary, reworkStopBug, "review", "rework_limit: 1\n", "")
	paused := f.run(t, append(shrinkingFrom(6), shrinkingFrom(5)...)...)
	require.Equal(t, "paused", paused.Outcome)
	db, err := sql.Open("sqlite", f.db)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE bugs SET status = 'completed' WHERE key = ?`, f.key)
	require.NoError(t, err)
	require.NoError(t, db.Close())
	out := f.sharkFails(t, "status", "resume", f.key, "--reason", "stale pause")
	require.Contains(t, out, "status no longer matches the derived rework pause")
	var markers int
	db, err = sql.Open("sqlite", f.db)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM entity_notes WHERE entity_type = 'bug' AND content LIKE 'Human resumed automatic rework:%'`).Scan(&markers))
	require.NoError(t, db.Close())
	require.Zero(t, markers, "a stale pause must not write a resume marker")
}

func runTC005(t *testing.T, binary string, entity reworkStopEntity) {
	f := newReworkStopEntityFixture(t, binary, entity, "review", "rework_limit: 1\n", "")
	first := f.run(t, append(shrinkingFrom(6), shrinkingFrom(5)...)...)
	require.Equal(t, reworkStopRun{Outcome: "paused", FinalStatus: entity.work, PauseReason: "rework_limit", Calls: 3}, first)

	assertTC005NoReset(t, f, entity)
	stalled := f.run(t, append([]string{gateReply("pass")}, shrinkingFrom(4)...)...)
	require.Equal(t, reworkStopRun{Outcome: "paused", FinalStatus: entity.work, PauseReason: "rework_limit", Calls: 0}, stalled,
		"release/re-claim, a workflow edit and generic notes leave the pause in place: no launch before resume")

	require.Contains(t, f.sharkFails(t, "status", "resume", f.key), "reason")
	require.Contains(t, f.sharkFails(t, "status", "resume", f.key, "--reason", "   "), "reason")
	var resumed struct {
		NoteID int64 `json:"note_id"`
		Marker struct {
			Status string `json:"status"`
			Reason string `json:"reason"`
		} `json:"marker"`
	}
	require.NoError(t, json.Unmarshal(f.shark(t, "status", "resume", f.key, "--reason", "  reviewed the open blockers  "), &resumed))
	require.Equal(t, entity.work, resumed.Marker.Status)
	require.Equal(t, "reviewed the open blockers", resumed.Marker.Reason, "the reason is trimmed")
	assertTC005HistoryShowsReason(t, f, entity.work)
	tieEntityNoteTimestamps(t, f, entity)

	after := f.run(t, append(append([]string{gateReply("pass")}, shrinkingFrom(3)...), shrinkingFrom(2)...)...)
	require.Equal(t, reworkStopRun{Outcome: "paused", FinalStatus: entity.work, PauseReason: "rework_limit", Calls: 4}, after,
		"after resume one rework is allowed again, and the ceiling governs the new window")
}

// assertTC005NoReset applies every event that must not reset the window.
func assertTC005NoReset(t *testing.T, f reworkStopFixture, entity reworkStopEntity) {
	t.Helper()
	var claim struct {
		SessionID string `json:"session_id"`
	}
	require.NoError(t, json.Unmarshal(f.shark(t, "claim", f.key, "--by", "tc005"), &claim))
	require.NotEmpty(t, claim.SessionID)
	f.shark(t, "release", f.key, "--session", claim.SessionID)
	f.shark(t, "create", "note", f.key, "generic progress note")
	forged := fmt.Sprintf(`{"record_kind":"human_rework_resume","marker_version":1,"entity_key":%q,"status":%q,"reason":"forged","authorizes_through_note_id":0}`, f.key, entity.work)
	out := f.sharkFails(t, "create", "note", f.key, "forged resume", "--type", "decision", "--metadata", forged)
	require.Contains(t, out, "reserved")
	path := filepath.Join(f.project, "shark-data", "workflow", entity.workflowFile)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	edited := strings.Replace(string(data), "  draft:\n    phase: planning\n", "  draft:\n    phase: planning\n    description: config-only edit\n", 1)
	require.NotEqual(t, string(data), edited)
	require.NoError(t, os.WriteFile(path, []byte(edited), 0o600))
}

func assertTC005HistoryShowsReason(t *testing.T, f reworkStopFixture, work string) {
	t.Helper()
	var history struct {
		History []struct {
			OldStatus string `json:"old_status"`
			NewStatus string `json:"new_status"`
			Notes     string `json:"notes"`
		} `json:"history"`
	}
	require.NoError(t, json.Unmarshal(f.shark(t, "status", "history", f.key), &history))
	require.NotEmpty(t, history.History)
	latest := history.History[0]
	require.Equal(t, work, latest.OldStatus)
	require.Equal(t, work, latest.NewStatus, "resume records the audit without changing status")
	require.Contains(t, latest.Notes, "reviewed the open blockers")
}

// tieEntityNoteTimestamps puts the marker and every earlier gate note in the
// same timestamp second, so only note ID can order the window.
func tieEntityNoteTimestamps(t *testing.T, f reworkStopFixture, entity reworkStopEntity) {
	t.Helper()
	db, err := sql.Open("sqlite", f.db)
	require.NoError(t, err)
	defer db.Close()
	entityType := map[string]string{"bug.yaml": "bug", "tech-debt.yaml": "tech_debt"}[entity.workflowFile]
	result, err := db.Exec(`UPDATE entity_notes SET created_at = '2026-01-01 00:00:00' WHERE entity_type = ?`, entityType)
	require.NoError(t, err)
	tied, err := result.RowsAffected()
	require.NoError(t, err)
	require.GreaterOrEqual(t, tied, int64(5), "gate summaries, generic note and marker share one second")
}
