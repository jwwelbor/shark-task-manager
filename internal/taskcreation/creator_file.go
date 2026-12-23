package taskcreation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/fileops"
	"github.com/jwwelbor/shark-task-manager/internal/patterns"
)

type taskFileTarget struct {
	filePath     string // Relative path for database
	fullFilePath string // Absolute path for file operations
	fileExists   bool
}

func (c *Creator) resolveTaskFilePath(
	ctx context.Context,
	input CreateTaskInput,
	normalizedFeatureKey string,
	key string,
) (taskFileTarget, error) {
	if input.Filename != "" {
		return c.resolveCustomTaskFilePath(input)
	}
	return c.resolveDefaultTaskFilePath(ctx, normalizedFeatureKey, key)
}

func (c *Creator) resolveCustomTaskFilePath(input CreateTaskInput) (taskFileTarget, error) {
	absPath, relPath, err := ValidateCustomFilename(input.Filename, c.projectRoot)
	if err != nil {
		return taskFileTarget{}, fmt.Errorf("invalid filename: %w", err)
	}
	info, statErr := os.Lstat(absPath)
	if statErr == nil {
		if !info.Mode().IsRegular() {
			return taskFileTarget{}, fmt.Errorf("file '%s' is not a regular file: %w", relPath, os.ErrInvalid)
		}
		return taskFileTarget{filePath: relPath, fullFilePath: absPath, fileExists: true}, nil
	}
	if !os.IsNotExist(statErr) {
		return taskFileTarget{}, fmt.Errorf("failed to check file status: %w", statErr)
	}
	if !input.Create {
		return taskFileTarget{}, fmt.Errorf("file '%s' does not exist. Use --create flag to create it", relPath)
	}
	return taskFileTarget{filePath: relPath, fullFilePath: absPath, fileExists: false}, nil
}

func (c *Creator) resolveDefaultTaskFilePath(ctx context.Context, normalizedFeatureKey, key string) (taskFileTarget, error) {
	// Derive task path from feature's stored location via PathResolver.
	featureBaseDir, err := c.pathResolver.ResolveTaskBaseDir(ctx, normalizedFeatureKey)
	if err != nil {
		return taskFileTarget{}, fmt.Errorf("failed to resolve task directory: %w", err)
	}
	filePath := filepath.Join(featureBaseDir, "tasks", key+".md")
	fullFilePath := filepath.Join(c.projectRoot, filePath)
	if err := os.MkdirAll(filepath.Dir(fullFilePath), 0755); err != nil {
		return taskFileTarget{}, fmt.Errorf("failed to create tasks directory: %w", err)
	}
	return taskFileTarget{filePath: filePath, fullFilePath: fullFilePath}, nil
}

func (c *Creator) handleFileCollision(ctx context.Context, tx *sql.Tx, filePath string, force bool) error {
	existingTask, err := c.taskRepo.GetByFilePath(ctx, filePath)
	if err != nil && err != sql.ErrNoRows {
		return fmt.Errorf("failed to check file collision: %w", err)
	}
	if existingTask == nil {
		return nil
	}
	if !force {
		return fmt.Errorf(
			"file '%s' is already claimed by task %s ('%s'). Use --force to reassign",
			filePath, existingTask.Key, existingTask.Title,
		)
	}
	if err := c.taskRepo.UpdateFilePathWithTx(ctx, tx, existingTask.Key, nil); err != nil {
		return fmt.Errorf("failed to unassign file from %s: %w", existingTask.Key, err)
	}
	return nil
}

func (c *Creator) writeTaskFile(input CreateTaskInput, filePath, markdown string) (*fileops.WriteResult, error) {
	writer := fileops.NewEntityFileWriter()
	logFunc := func(msg string) {
		if c.verbose {
			slog.Debug("task-creator", "msg", msg)
		}
	}
	// Always create missing files for default paths; respect input.Create for custom filenames.
	createIfMissing := input.Filename == "" || input.Create
	writeResult, err := writer.WriteEntityFile(fileops.WriteOptions{
		Content:         []byte(markdown),
		ProjectRoot:     c.projectRoot,
		FilePath:        filePath,
		Verbose:         c.verbose,
		EntityType:      "task",
		UseAtomicWrite:  true,
		CreateIfMissing: createIfMissing,
		Logger:          logFunc,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to write task file: %w", err)
	}
	return writeResult, nil
}

func commitTaskTx(tx *sql.Tx, fullFilePath string, writeResult *fileops.WriteResult) error {
	if err := tx.Commit(); err != nil {
		// A preflight absence does not prove ownership: the writer may have linked a raced-in file.
		if writeResult != nil && writeResult.Written {
			removeCreatedTaskFile(fullFilePath, writeResult.CreatedFileInfo)
		}
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
}

func isTaskFileLinked(fileExists bool, writeResult *fileops.WriteResult) bool {
	return fileExists || (writeResult != nil && writeResult.Linked)
}

// removeCreatedTaskFile best-effort compensates for a task file created by a
// transaction that failed to commit. The identity check and removal are not
// atomic; this assumes cooperating task creators use no-replace publication.
func removeCreatedTaskFile(path string, createdFileInfo os.FileInfo) {
	if createdFileInfo == nil {
		slog.Warn("cannot verify task file ownership after transaction commit failure", "path", path)
		return
	}
	currentFileInfo, statErr := os.Lstat(path)
	if errors.Is(statErr, os.ErrNotExist) {
		slog.Warn("task file is missing after transaction commit failure", "path", path)
		return
	}
	if statErr != nil {
		slog.Warn("failed to verify task file ownership after transaction commit failure",
			"path", path,
			"error", statErr,
		)
		return
	}
	if !os.SameFile(createdFileInfo, currentFileInfo) {
		slog.Warn("preserving task file after transaction commit failure because the path was replaced",
			"path", path,
		)
		return
	}
	if cleanupErr := os.Remove(path); cleanupErr != nil && !errors.Is(cleanupErr, os.ErrNotExist) {
		slog.Warn("failed to remove task file after transaction commit failure",
			"path", path,
			"error", cleanupErr,
		)
	}
}

// ValidateCustomFilename validates custom file paths for tasks, epics, and features.
// It enforces several security and naming constraints:
// - Filenames must be relative to the project root (no absolute paths)
// - Files must have a .md extension
// - Path traversal attempts (containing "..") are rejected
// - Resolved paths must stay within project boundaries
//
// Returns:
// - absPath: Absolute path for file system operations
// - relPath: Relative path for database storage (portable across systems)
// - error: Validation error, if any
//
// This function is shared across task, epic, and feature creation to ensure
// consistent filename validation across all entity types.
func ValidateCustomFilename(filename string, projectRoot string) (absPath string, relPath string, err error) {
	// 1. Reject absolute paths
	if filepath.IsAbs(filename) {
		return "", "", fmt.Errorf("filename must be relative to project root, got absolute path: %s", filename)
	}

	// 2. Clean the path (resolves ./ and normalizes separators)
	cleanPath := filepath.Clean(filename)

	// 3. Check for path traversal attempts
	if strings.Contains(cleanPath, "..") {
		return "", "", fmt.Errorf("invalid path: contains '..' (path traversal not allowed)")
	}

	// 4. Ensure path is within project boundaries
	fullPath := filepath.Join(projectRoot, cleanPath)
	if err := patterns.ValidatePathWithinProject(fullPath, projectRoot); err != nil {
		return "", "", fmt.Errorf("path validation failed: %w", err)
	}

	// 5. Validate file extension
	ext := filepath.Ext(cleanPath)
	if ext != ".md" {
		return "", "", fmt.Errorf("invalid file extension: %s (must be .md)", ext)
	}

	// 6. Ensure filename is not empty after cleaning
	base := filepath.Base(cleanPath)
	if base == "" || base == "." || base == ".." {
		return "", "", fmt.Errorf("invalid filename: resolved to empty or invalid path")
	}

	// 7. Convert to absolute path for file operations
	absPath, err = filepath.Abs(fullPath)
	if err != nil {
		return "", "", fmt.Errorf("failed to resolve absolute path: %w", err)
	}

	// 8. Store relative path for database (portable across systems)
	relPath = cleanPath

	return absPath, relPath, nil
}
