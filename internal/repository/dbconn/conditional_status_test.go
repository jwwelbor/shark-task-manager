package dbconn

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func TestConditionalStatusUpdatePreservesCompetingStatus(t *testing.T) {
	raw, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = raw.Close() })
	db := NewDB(raw)
	for _, table := range []string{"bugs", "change_cards", "epics", "features", "ideas", "questions", "sprints", "tech_debts"} {
		t.Run(table, func(t *testing.T) {
			_, err := raw.Exec(fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY, status TEXT, updated_at TEXT)", table))
			require.NoError(t, err)
			_, err = raw.Exec(fmt.Sprintf("INSERT INTO %s (id, status) VALUES (1, 'blocked')", table))
			require.NoError(t, err)
			updated, err := ConditionalStatusUpdate(context.Background(), db, table, 1, "working", "completed", table == "features")
			require.NoError(t, err)
			require.False(t, updated)
			var status string
			require.NoError(t, raw.QueryRow(fmt.Sprintf("SELECT status FROM %s WHERE id=1", table)).Scan(&status))
			require.Equal(t, "blocked", status)
			updated, err = ConditionalStatusUpdate(context.Background(), db, table, 1, "BLOCKED", "working", table == "features")
			require.NoError(t, err)
			require.True(t, updated)
			require.NoError(t, raw.QueryRow(fmt.Sprintf("SELECT status FROM %s WHERE id=1", table)).Scan(&status))
			require.Equal(t, "working", status)
		})
	}
	_, err = ConditionalStatusUpdate(context.Background(), db, "untrusted", 1, "a", "b", false)
	require.ErrorContains(t, err, "unsupported status table")
}
