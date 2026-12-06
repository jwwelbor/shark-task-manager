package contracts

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/cli/commands"
	"github.com/stretchr/testify/require"
)

const b108QuestionResponse = "QUESTION_RESPONSE_JSON: {\"summary\":\"B108 verified response\",\"evidence_pointer\":\"docs/fixture/question-evidence.md\"}\n"

const b108QuestionAuditSchema = `
CREATE TABLE b108_question_audit (event TEXT, question TEXT, session TEXT, responder TEXT, summary TEXT, pointer TEXT);
CREATE TRIGGER b108_question_response_recorded AFTER UPDATE OF context_data ON questions
WHEN json_array_length(json_extract(NEW.context_data,'$.question_state.responses'))=1
BEGIN
  INSERT INTO b108_question_audit VALUES (
   'record', NEW.key, json_extract(NEW.context_data,'$.question_state.responses[0].session_id'),
   json_extract(NEW.context_data,'$.question_state.responses[0].responder'),
   json_extract(NEW.context_data,'$.question_state.responses[0].summary'),
   json_extract(NEW.context_data,'$.question_state.responses[0].evidence_pointer'));
END;
CREATE TRIGGER b108_question_released AFTER DELETE ON entity_claims WHEN OLD.entity_type='question'
BEGIN
  INSERT INTO b108_question_audit VALUES ('release', OLD.entity_key, OLD.session_id, OLD.claimed_by, '', '');
END;
`

func TestB108R13_04TopLevelQuestionHandoffRecordsBeforeRelease(t *testing.T) {
	c := newB119CLIWithStatus(t, b119RecordingCLI(t), b108CascadeWorkflow, "active")
	b119Write(t, c.dir, "docs/fixture/question-evidence.md", "Question response fixture.\n")
	c.success(t, "question", "create", "B108 Question response", "--summary", "Question summary", "--requester", "release-owner")
	c.success(t, "question", "configure-workflow", "Q001", "--resolution-owner", "release-owner", "--responder", "alice", "--responder", "bob")
	conn, err := sql.Open("sqlite", c.dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	_, err = conn.Exec(b108QuestionAuditSchema)
	require.NoError(t, err)
	c.recordWorkers(t, b108QuestionResponse, "", "0")

	out, stderr, err := c.command(t, "run", "q001")
	require.NoError(t, err, "%s\n%s", out, stderr)
	result := b108DecodeRunResult(t, out)
	require.Equal(t, "Q001", result.EntityKey)
	require.Equal(t, "completed", result.Outcome, "%s\n%s", out, stderr)
	require.Equal(t, "answering", result.FinalStatus)
	require.Equal(t, 1, result.StagesCompleted)
	require.Len(t, c.launches(t), 1)
	require.NotContains(t, stderr, `"msg":"run.stage.transition"`)
	assertB108QuestionAudit(t, conn)
	var next commands.NextResponse
	require.NoError(t, json.Unmarshal(c.success(t, "next", "Q001"), &next))
	require.Equal(t, "bob", next.CurrentResponder)
}

func assertB108QuestionAudit(t *testing.T, conn *sql.DB) {
	t.Helper()
	rows, err := conn.Query("SELECT event, question, session, responder, summary, pointer FROM b108_question_audit ORDER BY rowid")
	require.NoError(t, err)
	defer rows.Close()
	var recorded, released [6]string
	require.True(t, rows.Next(), "record response")
	require.NoError(t, rows.Scan(&recorded[0], &recorded[1], &recorded[2], &recorded[3], &recorded[4], &recorded[5]))
	require.NotEmpty(t, recorded[2], "the response must name the acquired session")
	require.Equal(t, [6]string{"record", "Q001", recorded[2], "alice", "B108 verified response", "docs/fixture/question-evidence.md"}, recorded)
	require.True(t, rows.Next(), "release the session after recording the response")
	require.NoError(t, rows.Scan(&released[0], &released[1], &released[2], &released[3], &released[4], &released[5]))
	require.Equal(t, [6]string{"release", "Q001", recorded[2], "alice", "", ""}, released)
	require.False(t, rows.Next(), "only one response and one release under Alice's lease")
	require.NoError(t, rows.Err())
}
