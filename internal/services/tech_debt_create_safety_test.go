package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Independent document fixtures keep collision and persistence assertions from
// accepting the same rendering mistake made by the production generator.
const b112Placeholder = `---
tech_debt_key: TD-001
title: Retry debt
category: architecture
severity: high
slug: retry-debt
---

# Retry debt

## Description

[Describe the technical debt and its impact]

## Impact

[What is the impact of this tech debt?]

## Resolution Plan

[How should this be resolved?]

## Resolution Notes

[Notes on the resolution once complete]
`

func writeTechDebtFixture(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755), "create fixture directory")
	require.NoError(t, os.WriteFile(path, []byte(content), 0644), "write fixture")
}

func assertTechDebtDocument(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	require.NoError(t, err, "read document")
	assert.Equal(t, want, string(got), "document at %q", path)
}

func TestTechDebtService_Create_CollisionsPreserveDocumentsWithoutPersisting(t *testing.T) {
	for _, tc := range []struct {
		name, original, title string
		force                 bool
	}{
		{"substantive", "# Existing debt\n\nMaintainer notes.\n", "Retry debt", false},
		{"forced substantive", "# Existing debt\n\nMaintainer notes.\n", "Retry debt", true},
		{"matching placeholder requires force", b112Placeholder, "Retry debt", false},
		{"forced different placeholder", b112Placeholder, "Replacement debt", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "docs", "plan", "tech-debt", "TD-001.md")
			writeTechDebtFixture(t, path, tc.original)
			createCalls, deleteCalls := 0, 0
			svc := newTechDebtService(&mockTechDebtRepo{
				createFn: func(context.Context, *models.TechDebt) error { createCalls++; return nil },
				deleteFn: func(context.Context, int64) error { deleteCalls++; return nil },
			})
			svc.projectRoot = root
			created, linked, err := svc.CreateTechDebt(context.Background(), CreateTechDebtInput{
				Title: tc.title, Category: models.TechDebtCategoryArchitecture,
				Severity: models.TechDebtSeverityHigh, Force: tc.force,
			})
			require.Error(t, err)
			assert.Contains(t, err.Error(), "collision")
			assert.Nil(t, created)
			assert.False(t, linked)
			assert.Zero(t, createCalls)
			assert.Zero(t, deleteCalls)
			assertTechDebtDocument(t, path, tc.original)
		})
	}
}

func TestTechDebtService_Create_ForceRejectsNonRegularPaths(t *testing.T) {
	for _, pathKind := range []string{"directory", "symlink"} {
		t.Run(pathKind, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "docs", "plan", "tech-debt", "TD-001.md")
			targetPath := filepath.Join(root, "preserved.md")
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755), "create target parent")
			switch pathKind {
			case "directory":
				require.NoError(t, os.MkdirAll(path, 0755), "create existing directory")
			case "symlink":
				writeTechDebtFixture(t, targetPath, "PRESERVED-TARGET\n")
				if err := os.Symlink(targetPath, path); err != nil {
					t.Skipf("symlink creation is unavailable: %v", err)
				}
			}

			createCalls, deleteCalls := 0, 0
			svc := newTechDebtService(&mockTechDebtRepo{
				createFn: func(context.Context, *models.TechDebt) error { createCalls++; return nil },
				deleteFn: func(context.Context, int64) error { deleteCalls++; return nil },
			})
			svc.projectRoot = root
			created, linked, err := svc.CreateTechDebt(context.Background(), CreateTechDebtInput{
				Title: "Retry debt", Category: models.TechDebtCategoryArchitecture,
				Severity: models.TechDebtSeverityHigh, Force: true,
			})
			require.Error(t, err)
			assert.Contains(t, err.Error(), "existing path is not a regular file")
			assert.Nil(t, created)
			assert.False(t, linked)
			assert.Zero(t, createCalls)
			assert.Zero(t, deleteCalls)

			info, err := os.Lstat(path)
			require.NoError(t, err, "existing path must remain")
			if pathKind == "directory" {
				assert.True(t, info.IsDir(), "existing directory must be preserved")
				return
			}
			assert.Equal(t, os.ModeSymlink, info.Mode()&os.ModeSymlink)
			gotTarget, err := os.Readlink(path)
			require.NoError(t, err, "read preserved symlink")
			assert.Equal(t, targetPath, gotTarget)
			assertTechDebtDocument(t, targetPath, "PRESERVED-TARGET\n")
		})
	}
}

func TestTechDebtService_Create_ForceReusesExactDocumentWithoutWriting(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "docs", "plan", "tech-debt", "TD-001.md")
	writeTechDebtFixture(t, path, b112Placeholder)
	oldTime := time.Unix(100, 0)
	require.NoError(t, os.Chtimes(path, oldTime, oldTime), "set fixture timestamp")
	before, err := os.Stat(path)
	require.NoError(t, err, "stat fixture")
	createCalls := 0
	svc := newTechDebtService(&mockTechDebtRepo{
		createFn: func(_ context.Context, td *models.TechDebt) error {
			createCalls++
			td.ID = 17
			return nil
		},
	})
	svc.projectRoot = root
	created, linked, err := svc.CreateTechDebt(context.Background(), CreateTechDebtInput{
		Title: "Retry debt", Category: models.TechDebtCategoryArchitecture,
		Severity: models.TechDebtSeverityHigh, Force: true,
	})
	require.NoError(t, err)
	require.NotNil(t, created)
	assert.Equal(t, int64(17), created.ID)
	assert.True(t, linked)
	assert.Equal(t, 1, createCalls)
	after, err := os.Stat(path)
	require.NoError(t, err, "stat reused document")
	assert.True(t, os.SameFile(before, after), "exact-match reuse replaced the existing document")
	assert.True(t, after.ModTime().Equal(oldTime), "exact-match reuse rewrote the existing document")
	assertTechDebtDocument(t, path, b112Placeholder)
}

func TestTechDebtService_Create_WritesCompleteDocumentAfterPersistingPath(t *testing.T) {
	for _, pathKind := range []string{"default", "relative", "absolute"} {
		t.Run(pathKind, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join("docs", "plan", "tech-debt", "TD-001.md")
			var inputPath *string
			if pathKind != "default" {
				path = filepath.Join("custom", "debt.md")
				if pathKind == "absolute" {
					path = filepath.Join(root, path)
				}
				inputPath = &path
			}
			fullPath := path
			if !filepath.IsAbs(fullPath) {
				fullPath = filepath.Join(root, fullPath)
			}
			createCalls := 0
			svc := newTechDebtService(&mockTechDebtRepo{
				createFn: func(_ context.Context, td *models.TechDebt) error {
					createCalls++
					require.NotNil(t, td.FilePath)
					assert.Equal(t, path, *td.FilePath)
					_, statErr := os.Stat(fullPath)
					assert.ErrorIs(t, statErr, os.ErrNotExist, "DB insert must precede file write")
					return nil
				},
			})
			svc.projectRoot = root
			created, linked, err := svc.CreateTechDebt(context.Background(), CreateTechDebtInput{
				Title: "Retry debt", Category: models.TechDebtCategoryArchitecture,
				Severity: models.TechDebtSeverityHigh, FilePath: inputPath,
			})
			require.NoError(t, err)
			require.NotNil(t, created)
			assert.False(t, linked)
			assert.Equal(t, 1, createCalls)
			assertTechDebtDocument(t, fullPath, b112Placeholder)
		})
	}
}

func TestTechDebtService_Create_InvalidModelDoesNotCreateDocument(t *testing.T) {
	root := t.TempDir()
	createCalls := 0
	svc := newTechDebtService(&mockTechDebtRepo{
		createFn: func(_ context.Context, td *models.TechDebt) error {
			createCalls++
			return td.Validate()
		},
	})
	svc.projectRoot = root
	invalidSize := 4
	_, _, err := svc.CreateTechDebt(context.Background(), CreateTechDebtInput{
		Title: "Retry debt", Category: models.TechDebtCategoryArchitecture,
		Severity: models.TechDebtSeverityHigh, Size: &invalidSize,
	})
	require.Error(t, err, "invalid model must be rejected")
	assert.Zero(t, createCalls, "invalid model must not reach repository Create")
	path := filepath.Join(root, "docs", "plan", "tech-debt", "TD-001.md")
	_, statErr := os.Stat(path)
	assert.ErrorIs(t, statErr, os.ErrNotExist, "invalid input must not create a document at %q", path)
}

func TestTechDebtService_Create_ForceRequiresMatchingCompleteBody(t *testing.T) {
	const original = "---\ntech_debt_key: TD-001\ntitle: Retry debt\ncategory: architecture\nseverity: high\nslug: retry-debt\n---\nSAVED-CONTENT\n"
	for _, body := range []string{"SAVED-CONTENT", "DIFFERENT-CONTENT"} {
		t.Run(body, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "docs", "plan", "tech-debt", "TD-001.md")
			writeTechDebtFixture(t, path, original)
			createCalls := 0
			svc := newTechDebtService(&mockTechDebtRepo{
				createFn: func(context.Context, *models.TechDebt) error { createCalls++; return nil },
			})
			svc.projectRoot = root
			_, linked, err := svc.CreateTechDebt(context.Background(), CreateTechDebtInput{
				Title: "Retry debt", Category: models.TechDebtCategoryArchitecture,
				Severity: models.TechDebtSeverityHigh, Body: body, Force: true,
			})
			if body == "SAVED-CONTENT" {
				require.NoError(t, err)
				assert.True(t, linked)
				assert.Equal(t, 1, createCalls)
			} else {
				require.Error(t, err)
				assert.False(t, linked)
				assert.Zero(t, createCalls)
			}
			assertTechDebtDocument(t, path, original)
		})
	}
}

func TestTechDebtService_Create_WriteFailureDoesNotCreateOrDeleteRecord(t *testing.T) {
	root := t.TempDir()
	blocker := filepath.Join(root, "blocked")
	writeTechDebtFixture(t, blocker, "PRESERVE-PARENT-FILE")
	path := filepath.Join("blocked", "TD-001.md")
	createCalls, deleteCalls := 0, 0
	svc := newTechDebtService(&mockTechDebtRepo{
		createFn: func(context.Context, *models.TechDebt) error { createCalls++; return nil },
		deleteFn: func(context.Context, int64) error { deleteCalls++; return nil },
	})
	svc.projectRoot = root
	_, _, err := svc.CreateTechDebt(context.Background(), CreateTechDebtInput{
		Title: "Retry debt", Category: models.TechDebtCategoryArchitecture,
		Severity: models.TechDebtSeverityHigh, FilePath: &path,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), path)
	assert.Zero(t, createCalls)
	assert.Zero(t, deleteCalls)
	assertTechDebtDocument(t, blocker, "PRESERVE-PARENT-FILE")
}

func TestTechDebtService_Create_InsertErrorDoesNotLeaveOrphanDocument(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "docs", "plan", "tech-debt", "TD-001.md")
	insertErr := errors.New("last insert ID unavailable after commit")
	createCalls, deleteCalls := 0, 0
	svc := newTechDebtService(&mockTechDebtRepo{
		createFn: func(_ context.Context, td *models.TechDebt) error {
			createCalls++
			assert.Equal(t, "TD-001", td.Key)
			return insertErr
		},
		deleteFn: func(context.Context, int64) error { deleteCalls++; return nil },
	})
	svc.projectRoot = root
	created, linked, err := svc.CreateTechDebt(context.Background(), CreateTechDebtInput{
		Title: "Retry debt", Category: models.TechDebtCategoryArchitecture,
		Severity: models.TechDebtSeverityHigh,
	})
	require.ErrorIs(t, err, insertErr)
	assert.Nil(t, created)
	assert.False(t, linked)
	assert.Contains(t, err.Error(), "TD-001")
	assert.Equal(t, 1, createCalls)
	assert.Zero(t, deleteCalls)
	_, statErr := os.Stat(path)
	assert.ErrorIs(t, statErr, os.ErrNotExist, "DB-first insert error must not write a document")
}

func TestTechDebtService_Create_CanceledInsertLeavesNoDocumentAndAllowsCleanRetry(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "docs", "plan", "tech-debt", "TD-001.md")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	createCalls, deleteCalls, persistedRows := 0, 0, 0
	svc := newTechDebtService(&mockTechDebtRepo{
		generateNextKeyFn: func(context.Context) (string, error) { return "TD-001", nil },
		createFn: func(ctx context.Context, td *models.TechDebt) error {
			createCalls++
			if createCalls == 1 {
				cancel()
				return ctx.Err()
			}
			td.ID = 23
			persistedRows++
			return nil
		},
		deleteFn: func(context.Context, int64) error { deleteCalls++; return fmt.Errorf("deletion unavailable") },
	})
	svc.projectRoot = root
	input := CreateTechDebtInput{
		Title: "Retry debt", Category: models.TechDebtCategoryArchitecture,
		Severity: models.TechDebtSeverityHigh,
	}
	_, _, err := svc.CreateTechDebt(ctx, input)
	require.ErrorIs(t, err, context.Canceled)
	_, statErr := os.Stat(path)
	assert.ErrorIs(t, statErr, os.ErrNotExist)
	created, linked, err := svc.CreateTechDebt(context.Background(), input)
	require.NoError(t, err)
	require.NotNil(t, created)
	assert.Equal(t, int64(23), created.ID)
	assert.False(t, linked)
	assert.Equal(t, 2, createCalls)
	assert.Zero(t, deleteCalls)
	assert.Equal(t, 1, persistedRows)
	assertTechDebtDocument(t, path, b112Placeholder)
}

func TestTechDebtService_Create_ConcurrentCollisionRollsBackLoser(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "docs", "plan", "tech-debt", "TD-001.md")
	expected := map[string]string{
		"First debt":  "---\ntech_debt_key: TD-001\ntitle: First debt\ncategory: architecture\nseverity: high\nslug: first-debt\n---\nFIRST-BODY\n",
		"Second debt": "---\ntech_debt_key: TD-001\ntitle: Second debt\ncategory: architecture\nseverity: high\nslug: second-debt\n---\nSECOND-BODY\n",
	}
	var ready sync.WaitGroup
	ready.Add(2)
	var mu sync.Mutex
	var nextID int64
	titlesByID := make(map[int64]string)
	deleted := make(chan int64, 2)
	svc := newTechDebtService(&mockTechDebtRepo{
		generateNextKeyFn: func(context.Context) (string, error) { return "TD-001", nil },
		// Hold both inserts until each create has found the document missing.
		// Otherwise the loser can stop before its insert and has no row to delete.
		createFn: func(_ context.Context, td *models.TechDebt) error {
			ready.Done()
			ready.Wait()
			mu.Lock()
			nextID++
			td.ID, titlesByID[nextID] = nextID, td.Title
			mu.Unlock()
			return nil
		},
		deleteFn: func(_ context.Context, id int64) error { deleted <- id; return nil },
	})
	svc.projectRoot = root
	results := make(chan error, 2)
	for _, pair := range [][2]string{{"First debt", "FIRST-BODY"}, {"Second debt", "SECOND-BODY"}} {
		go func(title, body string) {
			_, _, err := svc.CreateTechDebt(context.Background(), CreateTechDebtInput{
				Title: title, Category: models.TechDebtCategoryArchitecture, Severity: models.TechDebtSeverityHigh, Body: body, Force: true,
			})
			results <- err
		}(pair[0], pair[1])
	}
	successes := 0
	for range 2 {
		if err := <-results; err == nil {
			successes++
		}
	}
	require.Equal(t, 1, successes)
	require.Len(t, deleted, 1)
	winnerTitle := "First debt"
	if titlesByID[<-deleted] == "First debt" {
		winnerTitle = "Second debt"
	}
	assertTechDebtDocument(t, path, expected[winnerTitle])
}

func TestTechDebtService_Create_ContentKeepsSingleFrontmatterBlock(t *testing.T) {
	root := t.TempDir()
	svc := newTechDebtService(&mockTechDebtRepo{})
	svc.projectRoot = root
	_, _, err := svc.CreateTechDebt(context.Background(), CreateTechDebtInput{
		Title: "Body debt", Category: models.TechDebtCategoryArchitecture,
		Severity: models.TechDebtSeverityMedium, Body: "CUSTOM-CONTENT-BODY\n\n",
	})
	require.NoError(t, err)
	assertTechDebtDocument(t, filepath.Join(root, "docs", "plan", "tech-debt", "TD-001.md"),
		"---\ntech_debt_key: TD-001\ntitle: Body debt\ncategory: architecture\nseverity: medium\nslug: body-debt\n---\nCUSTOM-CONTENT-BODY\n")
}
