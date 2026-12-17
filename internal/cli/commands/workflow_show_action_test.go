package commands

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/db"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/stretchr/testify/require"
)

func initCLITestGitRepo(t *testing.T, dir string) string {
	t.Helper()
	run := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v failed: %s", args, string(out))
		return strings.TrimSpace(string(out))
	}
	run("init")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test User")
	run("commit", "--allow-empty", "-m", "initial")
	return run("rev-parse", "HEAD")
}

func TestLookupEpicPlaceholders_PopulatesBaseCommitFromHistory(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	headSHA := initCLITestGitRepo(t, dir)
	dbPath := filepath.Join(dir, "test-epic-placeholders.db")
	cfgJSON := fmt.Sprintf(`{"database":{"backend":"sqlite","url":%q}}`, dbPath)
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".sharkconfig.json"), []byte(cfgJSON), 0o600))

	sqlDB, err := db.InitDB(dbPath)
	require.NoError(t, err)
	repoDB := repository.NewDB(sqlDB)
	epicRepo := repository.NewEpicRepository(repoDB)
	histRepo := repository.NewEntityHistoryRepository(repoDB)

	epic := &models.Epic{
		BaseEntity: models.BaseEntity{Key: "E16", Title: "Legacy Epic"},
		Status:     models.EpicStatusActive,
		Priority:   models.PriorityMedium,
	}
	require.NoError(t, epicRepo.Create(ctx, epic))
	require.NoError(t, histRepo.Create(ctx, &models.EntityHistory{
		EntityType: models.EntityTypeEpic,
		EntityID:   epic.ID,
		ToStatus:   "active",
		ChangedAt:  time.Now().Add(time.Minute),
	}))
	require.NoError(t, sqlDB.Close())

	origWD, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(dir))
	resetB036RootState(t)
	cli.GlobalConfig.DBPath = dbPath
	cli.ResetServices()
	cli.ResetWorkflowService()
	cli.ResetDB()
	config.ClearWorkflowCache()
	t.Cleanup(func() {
		cli.ResetServices()
		cli.ResetWorkflowService()
		cli.ResetDB()
		resetB036RootState(t)
		config.ClearWorkflowCache()
		_ = os.Chdir(origWD)
	})

	placeholders, err := lookupEpicPlaceholders(ctx, "E16")
	require.NoError(t, err)
	require.Equal(t, headSHA, placeholders["base_commit"])
}
