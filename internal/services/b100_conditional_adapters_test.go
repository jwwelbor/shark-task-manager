package services

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func TestB100ProductionAdaptersPreserveCompetingStatus(t *testing.T) {
	raw, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = raw.Close() })
	db := repository.NewDB(raw)
	cases := []struct {
		table string
		repo  EntityRepository
	}{
		{"epics", NewEpicRepositoryAdapter(repository.NewEpicRepository(db))},
		{"features", NewFeatureRepositoryAdapter(repository.NewFeatureRepository(db))},
		{"bugs", NewBugRepositoryAdapter(repository.NewBugRepository(db))},
		{"change_cards", NewChangeCardRepositoryAdapter(repository.NewChangeCardRepository(db))},
		{"tech_debts", NewTechDebtRepositoryAdapter(repository.NewTechDebtRepository(db))},
		{"questions", NewQuestionRepositoryAdapter(repository.NewQuestionRepository(db))},
		{"ideas", NewIdeaRepositoryAdapter(repository.NewIdeaRepository(db))},
		{"sprints", NewSprintRepositoryAdapter(repository.NewSprintRepository(db))},
	}
	for _, tc := range cases {
		t.Run(tc.table, func(t *testing.T) {
			_, err := raw.Exec(fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY, status TEXT, updated_at TEXT)", tc.table))
			require.NoError(t, err)
			_, err = raw.Exec(fmt.Sprintf("INSERT INTO %s (id, status) VALUES (1, 'blocked')", tc.table))
			require.NoError(t, err)
			updated, err := tc.repo.UpdateStatusIfCurrent(context.Background(), 1, "working", "completed")
			require.NoError(t, err)
			require.False(t, updated)
			var status string
			require.NoError(t, raw.QueryRow(fmt.Sprintf("SELECT status FROM %s WHERE id=1", tc.table)).Scan(&status))
			require.Equal(t, "blocked", status)
			updated, err = tc.repo.UpdateStatusIfCurrent(context.Background(), 1, "blocked", "working")
			require.NoError(t, err)
			require.True(t, updated)
			require.NoError(t, raw.QueryRow(fmt.Sprintf("SELECT status FROM %s WHERE id=1", tc.table)).Scan(&status))
			require.Equal(t, "working", status)
		})
	}
}
