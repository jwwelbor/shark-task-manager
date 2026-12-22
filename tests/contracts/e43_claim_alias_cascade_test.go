package contracts

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli/commands"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/bug"
	"github.com/jwwelbor/shark-task-manager/internal/repository/changecard"
	"github.com/jwwelbor/shark-task-manager/internal/repository/claim"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/epic"
	"github.com/jwwelbor/shark-task-manager/internal/repository/feature"
	"github.com/jwwelbor/shark-task-manager/internal/repository/note"
	"github.com/jwwelbor/shark-task-manager/internal/repository/question"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/repository/sprint"
	"github.com/jwwelbor/shark-task-manager/internal/repository/task"
	"github.com/jwwelbor/shark-task-manager/internal/repository/techdebt"
	"github.com/jwwelbor/shark-task-manager/internal/repository/worksession"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedAliasCascadeDB(t *testing.T) (*dbconn.DB, *services.ClaimService, *services.EntityRegistry) {
	t.Helper()
	sqlDB, err := db.InitImmediateDB(filepath.Join(t.TempDir(), "alias.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	for _, q := range []string{
		`INSERT INTO epics (key, title, status, priority, slug) VALUES ('E01', 'e', 'active', 'medium', 'example')`,
		`INSERT INTO features (epic_id, key, title, status, slug) VALUES (1, 'E01-F01', 'f', 'active', 'example')`,
		`INSERT INTO tasks (feature_id, key, title, status, slug) VALUES (1, 'T-E01-F01-001', 't', 'development', 'example')`,
		`INSERT INTO change_cards (key, title, slug) VALUES ('CC-001', 'c', 'example')`,
		`INSERT INTO bugs (key, title, status, severity, slug) VALUES ('B001', 'b', 'reported', 'medium', 'example')`,
		`INSERT INTO tech_debts (key, title, status, category, severity, slug) VALUES ('TD-001', 'td', 'identified', 'code-quality', 'medium', 'example')`,
		`INSERT INTO sprints (key, name, status, start_date, end_date, slug) VALUES ('S001', 's', 'planning', '2026-01-01', '2026-01-15', 'example')`,
		`INSERT INTO questions (key, title, status, summary, requester, slug) VALUES ('Q001', 'q', 'open', 's', 'r', 'example')`,
	} {
		_, err = sqlDB.Exec(q)
		require.NoError(t, err)
	}
	conn := dbconn.NewDB(sqlDB)
	ttl := time.Hour
	claimRepo := claim.NewRepository(conn)
	svc := services.NewClaimService(claimRepo, &ttl)
	svc.SetSessionLog(worksession.NewWorkSessionRepository(conn))
	svc.SetTaskResolver(task.NewTaskRepository(conn))

	reg := services.NewEntityRegistry()
	reg.Register(models.EntityTypeTask, services.NewTaskRepositoryAdapter(task.NewTaskRepository(conn)))
	reg.Register(models.EntityTypeEpic, services.NewEpicRepositoryAdapter(epic.NewEpicRepository(conn)))
	reg.Register(models.EntityTypeFeature, services.NewFeatureRepositoryAdapter(feature.NewFeatureRepository(conn)))
	reg.Register(models.EntityTypeChange, services.NewChangeCardRepositoryAdapter(changecard.NewChangeCardRepository(conn)))
	return conn, svc, reg
}

func deleteEntityForAliasTest(ctx context.Context, conn *dbconn.DB, kind string) error {
	switch kind {
	case "task":
		return task.NewTaskRepository(conn).Delete(ctx, 1)
	case "epic":
		return epic.NewEpicRepository(conn).Delete(ctx, 1)
	case "feature":
		return feature.NewFeatureRepository(conn).Delete(ctx, 1)
	case "change":
		return changecard.NewChangeCardRepository(conn).Delete(ctx, 1)
	case "bug":
		return bug.NewBugRepository(conn).Delete(ctx, 1)
	case "tech_debt":
		return techdebt.NewTechDebtRepository(conn).Delete(ctx, 1)
	case "sprint":
		return sprint.NewSprintRepository(conn).Delete(ctx, 1)
	case "question":
		return question.NewQuestionRepository(conn).Delete(ctx, 1)
	default:
		return nil
	}
}

type aliasCascadeCase struct {
	key, kind, wantCanonical, noteKey string
}

func runAliasClaimCascadeCase(t *testing.T, tc aliasCascadeCase) {
	t.Helper()
	ctx := context.Background()
	conn, svc, reg := seedAliasCascadeDB(t)
	if tc.noteKey != "" {
		require.Equal(t, tc.kind, commands.DetectEntityType(tc.key))
	}

	c, err := svc.Claim(ctx, services.ClaimInput{
		EntityType: tc.kind, EntityKey: tc.key, ClaimedBy: "uat", SessionID: "s-alias", Harness: "codex",
	})
	require.NoError(t, err)
	assert.Equal(t, tc.wantCanonical, c.EntityKey)

	// Verify HarnessResolver and session-bound NoteService work with alias input.
	resolver := services.NewHarnessResolver(claim.NewRepository(conn))
	h, err := resolver.Resolve(ctx, tc.kind, tc.key, services.HarnessIdentity{})
	require.NoError(t, err)
	assert.Equal(t, "codex", h.Type)
	if tc.noteKey != "" {
		noteSvc, nErr := services.NewNoteService(note.NewEntityNoteRepository(conn), reg)
		require.NoError(t, nErr)
		_, err = noteSvc.AddNoteForSession(ctx, models.EntityType(tc.kind), tc.noteKey, "comment", "ok", "uat", "", "s-alias", time.Hour)
		require.NoError(t, err)
	}
	if tc.kind == "task" {
		var taskID sql.NullInt64
		require.NoError(t, conn.QueryRowContext(ctx, `SELECT task_id FROM work_sessions WHERE entity_type='task'`).Scan(&taskID))
		assert.Equal(t, int64(1), taskID.Int64)
	}
	require.NoError(t, deleteEntityForAliasTest(ctx, conn, tc.kind))
	var nc, ns int
	require.NoError(t, conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_claims`).Scan(&nc))
	require.NoError(t, conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM work_sessions`).Scan(&ns))
	assert.Zero(t, nc)
	assert.Zero(t, ns)
}

func TestE43_R4_F2_AliasClaimSessionNoteAndCascade(t *testing.T) {
	cases := []aliasCascadeCase{
		{"T-E01-F01-001", "task", "T-E01-F01-001", "T-E01-F01-001"},
		{"E01-F01-001", "task", "T-E01-F01-001", ""},
		{"T-E01-F01-001-EXAMPLE", "task", "T-E01-F01-001", "T-E01-F01-001-example"},
		{"E01-EXAMPLE", "epic", "E01", "E01-example"},
		{"E01-F01-EXAMPLE", "feature", "E01-F01", "E01-F01-EXAMPLE"},
		{"F01", "feature", "E01-F01", "F01"},
		{"F01-EXAMPLE", "feature", "E01-F01", "F01-EXAMPLE"},
		{"C1", "change", "CC-001", "C1"},
		{"C001", "change", "CC-001", "C001"},
		{"CC001", "change", "CC-001", "CC001"},
		{"CC-001", "change", "CC-001", "CC-001"},
		{"B001-EXAMPLE", "bug", "B001", ""},
		{"TD-001-EXAMPLE", "tech_debt", "TD-001", ""},
		{"S001-EXAMPLE", "sprint", "S001", ""},
		{"Q001-EXAMPLE", "question", "Q001", ""},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			runAliasClaimCascadeCase(t, tc)
		})
	}
}

func TestE43_R4_F2_AmbiguousFeatureShorthandRejected(t *testing.T) {
	ctx := context.Background()
	conn, svc, _ := seedAliasCascadeDB(t)
	_, err := conn.ExecContext(ctx, `INSERT INTO epics (key, title, status, priority) VALUES ('E02', 'e2', 'active', 'medium')`)
	require.NoError(t, err)
	_, err = conn.ExecContext(ctx, `INSERT INTO features (epic_id, key, title, status) VALUES (2, 'E02-F01', 'f2', 'active')`)
	require.NoError(t, err)

	_, err = svc.Claim(ctx, services.ClaimInput{EntityType: "feature", EntityKey: "F01", ClaimedBy: "uat", SessionID: "s-amb"})
	require.Error(t, err)
	assert.ErrorIs(t, err, repoerr.ErrAmbiguousKey)
}

func TestE43_R4_F2_DigitLeadingSlugAliases(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		entityType, alias, want string
	}{
		{"task", "T-E01-F01-001-2FA-LOGIN", "T-E01-F01-001"},
		{"task", "E01-F01-001-2FA-LOGIN", "T-E01-F01-001"},
		{"epic", "E01-2FA-LOGIN", "E01"},
		{"feature", "E01-F01-2FA-LOGIN", "E01-F01"},
		{"feature", "F01-2FA-LOGIN", "E01-F01"},
		{"change", "C1-2FA-LOGIN", "CC-001"},
	}
	for _, tc := range cases {
		t.Run(tc.alias, func(t *testing.T) {
			sqlDB, err := db.InitImmediateDB(filepath.Join(t.TempDir(), "digit-slug.db"))
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() })
			for _, q := range []string{
				`INSERT INTO epics (key, title, status, priority, slug) VALUES ('E01', '2FA', 'active', 'medium', '2fa-login')`,
				`INSERT INTO features (epic_id, key, title, status, slug) VALUES (1, 'E01-F01', '2FA', 'active', '2fa-login')`,
				`INSERT INTO tasks (feature_id, key, title, status, slug) VALUES (1, 'T-E01-F01-001', '2FA', 'development', '2fa-login')`,
				`INSERT INTO change_cards (key, title, slug) VALUES ('CC-001', '2FA', '2fa-login')`,
			} {
				_, err = sqlDB.Exec(q)
				require.NoError(t, err)
			}
			conn := dbconn.NewDB(sqlDB)
			ttl := time.Hour
			svc := services.NewClaimService(claim.NewRepository(conn), &ttl)
			c, err := svc.Claim(ctx, services.ClaimInput{
				EntityType: tc.entityType, EntityKey: tc.alias, ClaimedBy: "uat", SessionID: "s-2fa",
			})
			require.NoError(t, err)
			assert.Equal(t, tc.want, c.EntityKey)
			require.NoError(t, deleteEntityForAliasTest(ctx, conn, tc.entityType))
			var remaining int
			require.NoError(t, conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_claims`).Scan(&remaining))
			assert.Zero(t, remaining)
		})
	}
}

func TestE43_R5_F3_FeatureNumericCompatibilityAliases(t *testing.T) {
	ctx := context.Background()
	for _, alias := range []string{"E01-F01-7", "E01-F01-07", "E01-F01-0007"} {
		t.Run(alias, func(t *testing.T) {
			conn, svc, _ := seedAliasCascadeDB(t)
			require.Equal(t, "feature", commands.DetectEntityType(alias))
			f, err := feature.NewFeatureRepository(conn).GetByKey(ctx, alias)
			require.NoError(t, err)
			require.Equal(t, "E01-F01", f.Key)

			// Canonical-first then alias must conflict.
			first, err := svc.Claim(ctx, services.ClaimInput{EntityType: "feature", EntityKey: f.Key, ClaimedBy: "first", SessionID: "s1"})
			require.NoError(t, err)
			assert.Equal(t, "E01-F01", first.EntityKey)
			_, err = svc.Claim(ctx, services.ClaimInput{EntityType: "feature", EntityKey: alias, ClaimedBy: "second", SessionID: "s2"})
			require.ErrorIs(t, err, claim.ErrAlreadyClaimed)

			// Alias-first then canonical must also conflict.
			_, err = svc.Release(ctx, "feature", f.Key, "s1", "released", false)
			require.NoError(t, err)
			aliased, err := svc.Claim(ctx, services.ClaimInput{EntityType: "feature", EntityKey: alias, ClaimedBy: "first", SessionID: "s3"})
			require.NoError(t, err)
			assert.Equal(t, "E01-F01", aliased.EntityKey)
			_, err = svc.Claim(ctx, services.ClaimInput{EntityType: "feature", EntityKey: f.Key, ClaimedBy: "second", SessionID: "s4"})
			require.ErrorIs(t, err, claim.ErrAlreadyClaimed)

			require.NoError(t, deleteEntityForAliasTest(ctx, conn, "feature"))
			for _, table := range []string{"entity_claims", "work_sessions"} {
				var n int
				require.NoError(t, conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE entity_type='feature'`).Scan(&n))
				assert.Zero(t, n, "remaining rows in %s", table)
			}
		})
	}
}

func TestE43_R5_F4_ChangeAliasCanonicalPrecedence(t *testing.T) {
	ctx := context.Background()
	t.Run("canonical_precedence_over_legacy_sibling", func(t *testing.T) {
		conn, svc, _ := seedAliasCascadeDB(t)
		_, err := conn.ExecContext(ctx, `INSERT INTO change_cards (key, title, slug) VALUES ('CC-1', 'legacy sibling', 'legacy')`)
		require.NoError(t, err)
		require.Equal(t, "change", commands.DetectEntityType("CC-1"))
		target, err := changecard.NewChangeCardRepository(conn).GetByKey(ctx, "CC-1")
		require.NoError(t, err)
		require.Equal(t, "CC-001", target.Key)

		first, err := svc.Claim(ctx, services.ClaimInput{EntityType: "change", EntityKey: "CC-001", ClaimedBy: "first", SessionID: "s1"})
		require.NoError(t, err)
		assert.Equal(t, "CC-001", first.EntityKey)
		_, err = svc.Claim(ctx, services.ClaimInput{EntityType: "change", EntityKey: "CC-1", ClaimedBy: "second", SessionID: "s2"})
		require.ErrorIs(t, err, claim.ErrAlreadyClaimed)

		_, err = svc.Release(ctx, "change", "CC-1", "s1", "released", false)
		require.NoError(t, err)
		aliased, err := svc.Claim(ctx, services.ClaimInput{EntityType: "change", EntityKey: "CC-1", ClaimedBy: "first", SessionID: "s3"})
		require.NoError(t, err)
		assert.Equal(t, "CC-001", aliased.EntityKey)
	})
	t.Run("legacy_only_fallback_when_canonical_absent", func(t *testing.T) {
		conn, svc, _ := seedAliasCascadeDB(t)
		_, err := conn.ExecContext(ctx, `DELETE FROM change_cards WHERE key='CC-001'`)
		require.NoError(t, err)
		_, err = conn.ExecContext(ctx, `INSERT INTO change_cards (key, title, slug) VALUES ('CC-1', 'legacy only', 'legacy')`)
		require.NoError(t, err)
		c, err := svc.Claim(ctx, services.ClaimInput{EntityType: "change", EntityKey: "CC-1", ClaimedBy: "first", SessionID: "s-leg"})
		require.NoError(t, err)
		assert.Equal(t, "CC-1", c.EntityKey)
	})
}
