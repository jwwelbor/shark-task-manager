package taskcreation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository"
	"github.com/jwwelbor/shark-task-manager/internal/templates"
	"github.com/jwwelbor/shark-task-manager/internal/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestValidateCustomFilename_ValidPaths tests successful validation of valid paths
func TestValidateCustomFilename_ValidPaths(t *testing.T) {
	tests := []struct {
		name          string
		filename      string
		projectRoot   string
		expectAbsEnd  string // Expected end of absolute path (platform-agnostic)
		expectRelPath string
	}{
		{
			name:          "simple_markdown_file",
			filename:      "test.md",
			projectRoot:   "/project",
			expectRelPath: "test.md",
			expectAbsEnd:  filepath.Join("project", "test.md"),
		},
		{
			name:          "markdown_in_subdirectory",
			filename:      "docs/plan/task.md",
			projectRoot:   "/project",
			expectRelPath: filepath.Join("docs", "plan", "task.md"),
			expectAbsEnd:  filepath.Join("project", "docs", "plan", "task.md"),
		},
		{
			name:          "relative_path_with_dot",
			filename:      "./docs/task.md",
			projectRoot:   "/project",
			expectRelPath: filepath.Join("docs", "task.md"),
			expectAbsEnd:  filepath.Join("project", "docs", "task.md"),
		},
		{
			name:          "nested_directories",
			filename:      "docs/plan/E01/E01-F01/task.md",
			projectRoot:   "/project",
			expectRelPath: filepath.Join("docs", "plan", "E01", "E01-F01", "task.md"),
			expectAbsEnd:  filepath.Join("project", "docs", "plan", "E01", "E01-F01", "task.md"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			absPath, relPath, err := ValidateCustomFilename(tt.filename, tt.projectRoot)

			require.NoError(t, err)
			assert.NotEmpty(t, absPath)
			assert.Equal(t, tt.expectRelPath, relPath)
			// Check that absolute path ends with expected path (platform-agnostic)
			assert.True(t, strings.HasSuffix(absPath, filepath.FromSlash(tt.expectAbsEnd)),
				"Expected absolute path to end with %s, got %s", tt.expectAbsEnd, absPath)
		})
	}
}

func TestCreator_CreateTask_PersistsDependencyRelationship(t *testing.T) {
	ctx := context.Background()
	database := test.GetTestDB()
	_, err := database.ExecContext(ctx, `DELETE FROM entity_relationships WHERE from_entity_type = 'task' AND from_entity_id IN (SELECT id FROM tasks WHERE key LIKE 'T-E96-F01-%')`)
	require.NoError(t, err)
	_, err = database.ExecContext(ctx, "DELETE FROM entity_history WHERE entity_type = 'task' AND entity_id IN (SELECT id FROM tasks WHERE key LIKE 'T-E96-F01-%')")
	require.NoError(t, err)
	_, err = database.ExecContext(ctx, "DELETE FROM tasks WHERE key LIKE 'T-E96-F01-%'")
	require.NoError(t, err)
	_, err = database.ExecContext(ctx, "DELETE FROM features WHERE key = 'E96-F01'")
	require.NoError(t, err)
	_, err = database.ExecContext(ctx, "DELETE FROM epics WHERE key = 'E96'")
	require.NoError(t, err)
	t.Cleanup(func() {
		for _, query := range []string{
			`DELETE FROM entity_relationships WHERE from_entity_type = 'task' AND from_entity_id IN (SELECT id FROM tasks WHERE key LIKE 'T-E96-F01-%')`,
			"DELETE FROM entity_history WHERE entity_type = 'task' AND entity_id IN (SELECT id FROM tasks WHERE key LIKE 'T-E96-F01-%')",
			"DELETE FROM tasks WHERE key LIKE 'T-E96-F01-%'",
			"DELETE FROM features WHERE key = 'E96-F01'",
			"DELETE FROM epics WHERE key = 'E96'",
		} {
			if _, err := database.ExecContext(context.Background(), query); err != nil {
				t.Errorf("cleanup dependency fixture: %v", err)
			}
		}
	})

	db := repository.NewDB(database)
	epicRepo := repository.NewEpicRepository(db)
	featureRepo := repository.NewFeatureRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	historyRepo := repository.NewEntityHistoryRepository(db)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E96", Title: "Dependency test"}, Status: models.EpicStatusDraft, Priority: models.PriorityMedium}
	require.NoError(t, epicRepo.Create(ctx, epic))
	featurePath := "docs/plan/E96-dependency/E96-F01/feature.md"
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E96-F01", Title: "Dependency feature", FilePath: &featurePath}, EpicID: epic.ID, Status: models.FeatureStatusDraft}
	require.NoError(t, featureRepo.Create(ctx, feature))
	dependency := &models.Task{BaseEntity: models.BaseEntity{Key: "T-E96-F01-001", Title: "Prerequisite"}, FeatureID: feature.ID, Status: models.TaskStatus("todo"), Priority: 5}
	require.NoError(t, taskRepo.Create(ctx, dependency))

	creator := NewCreator(db, NewKeyGenerator(taskRepo, featureRepo), NewValidator(epicRepo, featureRepo, taskRepo), templates.NewRenderer(templates.NewLoader("")), taskRepo, historyRepo, epicRepo, featureRepo, t.TempDir(), nil)
	result, err := creator.CreateTask(ctx, CreateTaskInput{EpicKey: "E96", FeatureKey: "F01", Title: "Dependent", AgentType: "general", Priority: 5, DependsOn: dependency.Key})
	require.NoError(t, err)

	rels, err := repository.NewEntityRelationshipRepository(db).GetOutgoing(ctx, models.EntityTypeTask, result.Task.ID, []models.EntityRelationshipType{models.EntityRelDependsOn})
	require.NoError(t, err)
	require.Len(t, rels, 1)
	assert.Equal(t, dependency.ID, rels[0].ToEntityID)
}

func TestResolveTaskCustomKey_RejectsMalformedKey(t *testing.T) {
	_, err := resolveTaskCustomKey("not-a-task-key", "E01-F01")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrInvalidTaskCustomKey), "error = %v", err)
}

func TestValidateTaskCustomKeyAvailability_PropagatesLookupError(t *testing.T) {
	lookupErr := errors.New("database unavailable")
	err := validateTaskCustomKeyAvailability(context.Background(), "T-E97-F01-001", func(context.Context, string) (*models.Task, error) {
		return nil, lookupErr
	}, func() (string, error) {
		t.Fatal("suggestion must not run after lookup error")
		return "", nil
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, lookupErr), "error = %v", err)
}

func TestCreator_CreateTask_CustomKeyPropagatesLookupError(t *testing.T) {
	ctx := context.Background()
	db := repository.NewDB(test.NewIsolatedTestDB(t))
	epicRepo := repository.NewEpicRepository(db)
	featureRepo := repository.NewFeatureRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	historyRepo := repository.NewEntityHistoryRepository(db)
	epic := &models.Epic{BaseEntity: models.BaseEntity{Key: "E97", Title: "Lookup error epic"}, Status: models.EpicStatusDraft, Priority: models.PriorityMedium}
	require.NoError(t, epicRepo.Create(ctx, epic))
	feature := &models.Feature{BaseEntity: models.BaseEntity{Key: "E97-F01", Title: "Lookup error feature"}, EpicID: epic.ID, Status: models.FeatureStatusDraft}
	require.NoError(t, featureRepo.Create(ctx, feature))

	creator := NewCreator(db, NewKeyGenerator(taskRepo, featureRepo), NewValidator(epicRepo, featureRepo, taskRepo), templates.NewRenderer(templates.NewLoader("")), taskRepo, historyRepo, epicRepo, featureRepo, t.TempDir(), nil)
	lookupErr := errors.New("database unavailable")
	creator.taskKeyLookup = func(context.Context, string) (*models.Task, error) { return nil, lookupErr }

	_, err := creator.CreateTask(ctx, CreateTaskInput{EpicKey: "E97", FeatureKey: "F01", Title: "Must not create", AgentType: "general", Priority: 5, CustomKey: "T-E97-F01-001"})
	require.Error(t, err)
	assert.True(t, errors.Is(err, lookupErr), "error = %v", err)
	var taskCount int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM tasks WHERE key = ?", "T-E97-F01-001").Scan(&taskCount))
	assert.Zero(t, taskCount)
}

// TestValidateCustomFilename_InvalidPaths tests rejection of invalid paths
func TestValidateCustomFilename_InvalidPaths(t *testing.T) {
	for _, tt := range invalidCustomFilenameCases() {
		t.Run(tt.name, func(t *testing.T) {
			absPath, relPath, err := ValidateCustomFilename(tt.filename, tt.projectRoot)

			assert.Error(t, err)
			assert.Empty(t, absPath)
			assert.Empty(t, relPath)
			assert.Contains(t, err.Error(), tt.expectError)
		})
	}
}

// TestValidateCustomFilename_PathNormalization tests path normalization
func TestValidateCustomFilename_PathNormalization(t *testing.T) {
	tests := []struct {
		name          string
		filename      string
		expectRelPath string
	}{
		{
			name:          "forward_slashes_normalized",
			filename:      "docs/plan/task.md",
			expectRelPath: filepath.Join("docs", "plan", "task.md"),
		},
		{
			name:          "mixed_slashes_normalized",
			filename:      "./docs/plan/task.md",
			expectRelPath: filepath.Join("docs", "plan", "task.md"),
		},
		{
			name:          "leading_dot_slash_removed",
			filename:      "./task.md",
			expectRelPath: "task.md",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, relPath, err := ValidateCustomFilename(tt.filename, "/project")

			require.NoError(t, err)
			assert.Equal(t, tt.expectRelPath, relPath)
		})
	}
}

// TestValidateCustomFilename_CasePreservation tests that case is preserved
func TestValidateCustomFilename_CasePreservation(t *testing.T) {
	_, relPath, err := ValidateCustomFilename("Docs/Plan/MyTask.md", "/project")

	require.NoError(t, err)
	// Case should be preserved in the relative path
	assert.Contains(t, relPath, "Docs")
	assert.Contains(t, relPath, "Plan")
	assert.Contains(t, relPath, "MyTask")
}

// TestValidateCustomFilename_SpecialCharacters tests handling of special characters
func TestValidateCustomFilename_SpecialCharacters(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		valid    bool
	}{
		{
			name:     "hyphenated_filename",
			filename: "my-task-name.md",
			valid:    true,
		},
		{
			name:     "underscored_filename",
			filename: "my_task_name.md",
			valid:    true,
		},
		{
			name:     "numbered_filename",
			filename: "task-001.md",
			valid:    true,
		},
		{
			name:     "numbers_in_path",
			filename: "E01/E01-F01/001.md",
			valid:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := ValidateCustomFilename(tt.filename, "/project")

			if tt.valid {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}

// TestValidateCustomFilename_DeepNesting tests deeply nested paths
func TestValidateCustomFilename_DeepNesting(t *testing.T) {
	// Deep nesting should be valid
	_, relPath, err := ValidateCustomFilename(
		"docs/plan/E01/E01-F01/E01-F01-sub/task.md",
		"/project",
	)

	assert.NoError(t, err)
	assert.NotEmpty(t, relPath)
}

// TestValidateCustomFilename_AbsPathResolution tests absolute path resolution
func TestValidateCustomFilename_AbsPathResolution(t *testing.T) {
	absPath, _, err := ValidateCustomFilename("docs/task.md", "/project")

	require.NoError(t, err)
	// Absolute path should be absolute
	assert.True(t, filepath.IsAbs(absPath))
	// Should contain the project root
	assert.True(t, strings.HasPrefix(absPath, "/project") || absPath[0] == filepath.Separator)
}

// TestValidateCustomFilename_ConsistentResults tests that same input gives consistent output
func TestValidateCustomFilename_ConsistentResults(t *testing.T) {
	filename := "docs/plan/task.md"
	projectRoot := "/project"

	// Call multiple times
	absPath1, relPath1, err1 := ValidateCustomFilename(filename, projectRoot)
	absPath2, relPath2, err2 := ValidateCustomFilename(filename, projectRoot)

	require.NoError(t, err1)
	require.NoError(t, err2)
	assert.Equal(t, relPath1, relPath2)
	assert.Equal(t, absPath1, absPath2)
}

// TestCreator_FileExistsAssignsFile tests that when a file exists and --file is provided, it assigns the file
func TestCreator_FileExistsAssignsFile(t *testing.T) {
	ctx := context.Background()
	f := setupCreatorTestFixture(t, ctx, creatorFixtureOpts{
		epicKey:      "E98",
		epicTitle:    "Test Epic for File Exists",
		featureKey:   "E98-F98",
		featureTitle: "Test Feature for File Exists",
	})

	existingFilePath := filepath.Join(f.tempDir, "docs", "existing-task.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(existingFilePath), 0755))
	existingContent := []byte("# Existing Task\n\nThis file already exists.")
	require.NoError(t, os.WriteFile(existingFilePath, existingContent, 0644))

	// A directory at a custom task path is not an existing task document.
	assertDirectoryRejectedAsTaskFile(t, ctx, f)

	result, err := f.creator.CreateTask(ctx, CreateTaskInput{
		EpicKey:    "E98",
		FeatureKey: "F98",
		Title:      "Test Task with Existing File",
		AgentType:  "general",
		Priority:   5,
		Filename:   "docs/existing-task.md",
	})
	require.NoError(t, err)
	require.NotNil(t, result)
	require.NotNil(t, result.Task)
	require.NotNil(t, result.Task.FilePath)
	assert.Equal(t, filepath.Join("docs", "existing-task.md"), *result.Task.FilePath)

	actualContent, err := os.ReadFile(existingFilePath)
	require.NoError(t, err)
	assert.Equal(t, existingContent, actualContent, "Existing file should not be overwritten")

	cleanupCreatorTestFixture(ctx, f, result.Task.ID)
}

// TestCreator_FileDoesNotExistWithCreateFlagCreatesFile tests that when file doesn't exist and --create is provided, it creates the file
func TestCreator_FileDoesNotExistWithCreateFlagCreatesFile(t *testing.T) {
	ctx := context.Background()
	f := setupCreatorTestFixture(t, ctx, creatorFixtureOpts{
		epicKey:      "E97",
		epicTitle:    "Test Epic for File Creation",
		featureKey:   "E97-F97",
		featureTitle: "Test Feature for File Creation",
	})

	newFilePath := filepath.Join(f.tempDir, "docs", "new-task.md")
	_, err := os.Stat(newFilePath)
	assert.True(t, os.IsNotExist(err), "File should not exist initially")

	result, err := f.creator.CreateTask(ctx, CreateTaskInput{
		EpicKey:    "E97",
		FeatureKey: "F97",
		Title:      "Test Task with New File",
		AgentType:  "general",
		Priority:   5,
		Filename:   "docs/new-task.md",
		Create:     true,
	})
	require.NoError(t, err)
	require.NotNil(t, result)
	require.NotNil(t, result.Task)
	require.NotNil(t, result.Task.FilePath)
	assert.Equal(t, filepath.Join("docs", "new-task.md"), *result.Task.FilePath)

	_, err = os.Stat(newFilePath)
	assert.NoError(t, err, "File should have been created")
	content, err := os.ReadFile(newFilePath)
	require.NoError(t, err)
	assert.NotEmpty(t, content, "Created file should have content")
	assert.Contains(t, string(content), "Test Task with New File", "File should contain task title")

	cleanupCreatorTestFixture(ctx, f, result.Task.ID)
}

// TestCreator_FileDoesNotExistWithoutCreateFlagFails tests that when file doesn't exist and --create is NOT provided, it fails
func TestCreator_FileDoesNotExistWithoutCreateFlagFails(t *testing.T) {
	ctx := context.Background()
	f := setupCreatorTestFixture(t, ctx, creatorFixtureOpts{
		epicKey:      "E96",
		epicTitle:    "Test Epic for File Not Found",
		featureKey:   "E96-F96",
		featureTitle: "Test Feature for File Not Found",
	})

	nonExistentFilePath := filepath.Join(f.tempDir, "docs", "nonexistent-task.md")
	_, err := os.Stat(nonExistentFilePath)
	assert.True(t, os.IsNotExist(err), "File should not exist initially")

	result, err := f.creator.CreateTask(ctx, CreateTaskInput{
		EpicKey:    "E96",
		FeatureKey: "F96",
		Title:      "Test Task with Missing File",
		AgentType:  "general",
		Priority:   5,
		Filename:   "docs/nonexistent-task.md",
		Create:     false,
	})
	assert.Error(t, err, "Should fail when file doesn't exist and --create flag is not provided")
	assert.Nil(t, result, "Result should be nil on error")
	assert.Contains(t, err.Error(), "does not exist", "Error should mention file doesn't exist")

	_, err = os.Stat(nonExistentFilePath)
	assert.True(t, os.IsNotExist(err), "File should not have been created")

	tasks, err := f.taskRepo.List(ctx)
	require.NoError(t, err)
	for _, task := range tasks {
		assert.NotEqual(t, "Test Task with Missing File", task.Title, "Task should not exist in database")
	}

	cleanupCreatorTestFixture(ctx, f, 0)
}

// TestCreator_UsesWorkflowConfigEntryStatus tests that new tasks use the first entry
// status from workflow config's special_statuses._start_ instead of hardcoded TaskStatusTodo
func TestCreator_UsesWorkflowConfigEntryStatus(t *testing.T) {
	ctx := context.Background()
	tempDir := t.TempDir()
	writeCustomEntryWorkflowConfig(t, tempDir)
	f := setupCreatorTestFixture(t, ctx, creatorFixtureOpts{
		epicKey:         "E99",
		epicTitle:       "Test Epic for Workflow Config",
		featureKey:      "E99-F99",
		featureTitle:    "Test Feature for Workflow Config",
		featureFilePath: "docs/plan/E99/E99-F99/prd.md",
		tempDir:         tempDir,
	})

	result, err := f.creator.CreateTask(ctx, CreateTaskInput{
		EpicKey:    "E99",
		FeatureKey: "F99",
		Title:      "Test Task for Workflow Config",
		AgentType:  "general",
		Priority:   5,
	})
	require.NoError(t, err)
	require.NotNil(t, result)
	require.NotNil(t, result.Task)
	assert.Equal(t, "draft", string(result.Task.Status),
		"Task status should be 'draft' (first entry status from workflow config special_statuses._start_), not hardcoded 'todo'")

	cleanupCreatorTestFixture(ctx, f, result.Task.ID)
}

// TestCreator_StandaloneFeatureFileCreatesTaskUnderFeatureDir tests that when a feature
// has a standalone file path (e.g., "docs/plan/E01-epic/F11-feature.md" not in a feature folder),
// tasks are created under the feature file's directory using the database-driven path:
// "docs/plan/E88-test-epic-standalone/tasks/T-E88-F88-001.md"
//
// The path is derived from the feature's file_path in the database, NOT reconstructed from slugs.
func TestCreator_StandaloneFeatureFileCreatesTaskUnderFeatureDir(t *testing.T) {
	ctx := context.Background()
	standaloneFilePath := "docs/plan/E88-test-epic-standalone/F88-standalone-feature.md"
	f := setupCreatorTestFixture(t, ctx, creatorFixtureOpts{
		epicKey:         "E88",
		epicTitle:       "Test Epic for Standalone Feature File",
		epicSlug:        "test-epic-standalone",
		epicStatus:      models.EpicStatusActive,
		featureKey:      "E88-F88",
		featureTitle:    "Standalone Feature File",
		featureSlug:     "standalone-feature",
		featureFilePath: standaloneFilePath,
	})

	result, err := f.creator.CreateTask(ctx, CreateTaskInput{
		EpicKey:    "E88",
		FeatureKey: "E88-F88",
		Title:      "Test Task in Proper Feature Folder",
		AgentType:  "general",
		Priority:   5,
	})
	require.NoError(t, err)
	require.NotNil(t, result)
	require.NotNil(t, result.Task)
	require.NotNil(t, result.Task.FilePath)

	expectedPrefix := filepath.Join(filepath.Dir(standaloneFilePath), "tasks")
	assert.True(t, strings.HasPrefix(*result.Task.FilePath, expectedPrefix),
		"Task should be under the feature file's directory: expected prefix %s, got %s",
		expectedPrefix, *result.Task.FilePath)
	assert.Contains(t, *result.Task.FilePath, "E88-test-epic-standalone",
		"Task path should contain the epic folder from the feature's file_path")
	assert.True(t, strings.HasSuffix(*result.Task.FilePath, ".md"),
		"Task file should end with .md")

	cleanupCreatorTestFixture(ctx, f, result.Task.ID)
}
