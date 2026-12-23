package taskcreation

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type invalidCustomFilenameCase struct {
	name        string
	filename    string
	projectRoot string
	expectError string
}

func invalidCustomFilenameCases() []invalidCustomFilenameCase {
	return []invalidCustomFilenameCase{
		{
			name:        "absolute_path_rejected",
			filename:    "/absolute/path.md",
			projectRoot: "/project",
			expectError: "absolute path",
		},
		{
			name:        "path_traversal_double_dot",
			filename:    "../outside.md",
			projectRoot: "/project",
			expectError: "..",
		},
		{
			name:        "path_traversal_in_middle",
			filename:    "docs/../../../outside.md",
			projectRoot: "/project",
			expectError: "..",
		},
		{
			name:        "wrong_extension_txt",
			filename:    "file.txt",
			projectRoot: "/project",
			expectError: "file extension",
		},
		{
			name:        "wrong_extension_none",
			filename:    "file",
			projectRoot: "/project",
			expectError: "file extension",
		},
		{
			name:        "empty_filename",
			filename:    "",
			projectRoot: "/project",
			expectError: "file extension",
		},
		{
			name:        "dot_only",
			filename:    ".",
			projectRoot: "/project",
			expectError: "file extension",
		},
		{
			name:        "double_dot_only",
			filename:    "..",
			projectRoot: "/project",
			expectError: "..",
		},
	}
}

type creatorTestFixture struct {
	database *sql.DB
	taskRepo *repository.TaskRepository
	epic     *models.Epic
	feature  *models.Feature
	creator  *Creator
	tempDir  string
}

type creatorFixtureOpts struct {
	epicKey         string
	epicTitle       string
	epicSlug        string
	epicStatus      models.EpicStatus
	featureKey      string
	featureTitle    string
	featureSlug     string
	featureFilePath string
	tempDir         string
}

func resetCreatorFixtureRows(t *testing.T, ctx context.Context, database *sql.DB, epicKey string) {
	t.Helper()
	_, err := database.ExecContext(ctx, "DELETE FROM tasks WHERE key LIKE ?", "T-"+epicKey+"-%")
	require.NoError(t, err)
	_, err = database.ExecContext(ctx, "DELETE FROM features WHERE key LIKE ?", epicKey+"-%")
	require.NoError(t, err)
	_, err = database.ExecContext(ctx, "DELETE FROM epics WHERE key = ?", epicKey)
	require.NoError(t, err)
}

func newTestCreator(
	db *repository.DB,
	epicRepo *repository.EpicRepository,
	featureRepo *repository.FeatureRepository,
	taskRepo *repository.TaskRepository,
	tempDir string,
) *Creator {
	return NewCreator(
		db,
		NewKeyGenerator(taskRepo, featureRepo),
		NewValidator(epicRepo, featureRepo, taskRepo),
		templates.NewRenderer(templates.NewLoader("")),
		taskRepo,
		repository.NewEntityHistoryRepository(db),
		epicRepo,
		featureRepo,
		tempDir,
		nil,
	)
}

func setupCreatorTestFixture(t *testing.T, ctx context.Context, opts creatorFixtureOpts) creatorTestFixture {
	t.Helper()
	tempDir := opts.tempDir
	if tempDir == "" {
		tempDir = t.TempDir()
	}

	database := test.GetTestDB()
	resetCreatorFixtureRows(t, ctx, database, opts.epicKey)

	db := repository.NewDB(database)
	epicRepo := repository.NewEpicRepository(db)
	featureRepo := repository.NewFeatureRepository(db)
	taskRepo := repository.NewTaskRepository(db)

	epicStatus := opts.epicStatus
	if epicStatus == "" {
		epicStatus = models.EpicStatusDraft
	}
	epic := &models.Epic{
		BaseEntity: models.BaseEntity{Key: opts.epicKey, Title: opts.epicTitle, Slug: optionalStringPtr(opts.epicSlug)},
		Status:     epicStatus,
		Priority:   models.PriorityMedium,
	}
	require.NoError(t, epicRepo.Create(ctx, epic))

	feature := &models.Feature{
		BaseEntity: models.BaseEntity{
			Key:      opts.featureKey,
			Title:    opts.featureTitle,
			Slug:     optionalStringPtr(opts.featureSlug),
			FilePath: optionalStringPtr(opts.featureFilePath),
		},
		EpicID: epic.ID,
		Status: models.FeatureStatusDraft,
	}
	require.NoError(t, featureRepo.Create(ctx, feature))

	creator := newTestCreator(db, epicRepo, featureRepo, taskRepo, tempDir)
	return creatorTestFixture{database: database, taskRepo: taskRepo, epic: epic, feature: feature, creator: creator, tempDir: tempDir}
}

func optionalStringPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func cleanupCreatorTestFixture(ctx context.Context, f creatorTestFixture, taskID int64) {
	if taskID > 0 {
		_, _ = f.database.ExecContext(ctx, "DELETE FROM tasks WHERE id = ?", taskID)
	}
	_, _ = f.database.ExecContext(ctx, "DELETE FROM features WHERE id = ?", f.feature.ID)
	_, _ = f.database.ExecContext(ctx, "DELETE FROM epics WHERE id = ?", f.epic.ID)
}

func assertDirectoryRejectedAsTaskFile(t *testing.T, ctx context.Context, f creatorTestFixture) {
	t.Helper()
	existingDirectoryPath := filepath.Join(f.tempDir, "docs", "existing-directory.md")
	require.NoError(t, os.Mkdir(existingDirectoryPath, 0755))
	_, err := f.creator.CreateTask(ctx, CreateTaskInput{
		EpicKey:    f.epic.Key,
		FeatureKey: "F98",
		Title:      "Test Task incorrectly linked to directory",
		AgentType:  "general",
		Priority:   5,
		Filename:   "docs/existing-directory.md",
	})
	require.Error(t, err)
	require.ErrorIs(t, err, os.ErrInvalid)
	info, err := os.Stat(existingDirectoryPath)
	require.NoError(t, err)
	assert.True(t, info.IsDir(), "task creation must preserve the existing directory")
	var createdTaskCount int
	err = f.database.QueryRowContext(ctx, "SELECT COUNT(*) FROM tasks WHERE key LIKE ?", "T-"+f.epic.Key+"-%").Scan(&createdTaskCount)
	require.NoError(t, err)
	assert.Zero(t, createdTaskCount, "a directory must not be committed as a task file")
}

func writeCustomEntryWorkflowConfig(t *testing.T, tempDir string) {
	t.Helper()
	workflowConfig := map[string]interface{}{
		"status_flow_version": "1.0",
		"special_statuses": map[string][]string{
			"_start_":    {"draft", "ready_for_development"},
			"_complete_": {"completed", "cancelled"},
		},
		"status_flow": map[string][]string{
			"draft":                 {"ready_for_refinement"},
			"ready_for_refinement":  {"in_refinement"},
			"in_refinement":         {"ready_for_development"},
			"ready_for_development": {"in_development"},
			"in_development":        {"completed"},
			"completed":             {},
		},
		"status_metadata": map[string]interface{}{
			"draft": map[string]interface{}{
				"color":       "gray",
				"description": "Initial draft status",
				"phase":       "planning",
			},
		},
	}
	configData, err := json.MarshalIndent(workflowConfig, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(tempDir, ".sharkconfig.json"), configData, 0644))
	config.ClearWorkflowCache()
	t.Cleanup(config.ClearWorkflowCache)
}
