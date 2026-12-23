// Package services provides the business logic layer for the shark task manager.
package services

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// FeatureTasks returns tasks for a feature with status/agent/blocked/tag filtering
// and limit/offset pagination.
//
// Tag filter (REQ-F-008): when opts.Tags is non-empty and tagSvc is wired, the task
// list is intersected with the tag-matched ID set BEFORE the other filters and
// pagination. Total reflects the post-tag-filter count.
//
// Tag decoration (REQ-F-005): one AttachedTagNamesByIDs call after pagination covers
// only the IDs in the returned page.  When tagSvc is nil, opts.Tags is silently
// ignored and every ViewerTask carries Tags: []string{} (REQ-F-015, ADR-F06-2).
func (s *ViewerService) FeatureTasks(ctx context.Context, featureKey string, opts FeatureTaskOptions) (*FeatureTasksResponse, error) {
	limit := clampFeatureTaskLimit(opts.Limit)
	f, err := s.featureRepo.GetByKey(ctx, featureKey)
	if err != nil {
		return nil, fmt.Errorf("viewer feature tasks: feature %q not found: %w", featureKey, err)
	}
	tasksWithRels, err := s.taskRepo.ListByFeatureWithViewerRelationships(ctx, f.ID)
	if err != nil {
		return nil, fmt.Errorf("viewer feature tasks: failed to list tasks for feature %s: %w", featureKey, err)
	}
	sortFeatureTasks(tasksWithRels)
	tasksWithRels, err = s.filterFeatureTasksByTags(ctx, tasksWithRels, opts.Tags)
	if err != nil {
		return nil, err
	}
	total := len(tasksWithRels)
	page := paginateFeatureTasks(filterFeatureTasksByAttrs(tasksWithRels, opts), opts.Offset, limit)
	viewerTasks := s.buildViewerTasks(page)
	s.decorateViewerTaskTags(ctx, viewerTasks)
	return &FeatureTasksResponse{FeatureKey: featureKey, Total: total, Tasks: viewerTasks}, nil
}

func clampFeatureTaskLimit(limit int) int {
	if limit <= 0 {
		return 200
	}
	if limit > 500 {
		return 500
	}
	return limit
}

func sortFeatureTasks(tasksWithRels []*models.ViewerTaskWithRelationships) {
	sort.Slice(tasksWithRels, func(i, j int) bool {
		oi, oj := maxInt, maxInt
		if tasksWithRels[i].ExecutionOrder != nil {
			oi = *tasksWithRels[i].ExecutionOrder
		}
		if tasksWithRels[j].ExecutionOrder != nil {
			oj = *tasksWithRels[j].ExecutionOrder
		}
		if oi != oj {
			return oi < oj
		}
		if tasksWithRels[i].Priority != tasksWithRels[j].Priority {
			return tasksWithRels[i].Priority > tasksWithRels[j].Priority
		}
		return tasksWithRels[i].CreatedAt.Before(tasksWithRels[j].CreatedAt)
	})
}

func (s *ViewerService) filterFeatureTasksByTags(ctx context.Context, tasks []*models.ViewerTaskWithRelationships, tags []string) ([]*models.ViewerTaskWithRelationships, error) {
	if len(tags) == 0 || s.tagSvc == nil {
		return tasks, nil
	}
	taggedIDs, err := s.tagSvc.EntityIDsByTags(ctx, models.EntityTypeTask, tags, TagQueryOpAnd)
	if err != nil {
		return nil, err // propagate *UnregisteredTagError unchanged
	}
	idSet := make(map[int64]struct{}, len(taggedIDs))
	for _, id := range taggedIDs {
		idSet[id] = struct{}{}
	}
	out := make([]*models.ViewerTaskWithRelationships, 0, len(tasks))
	for _, t := range tasks {
		if _, ok := idSet[t.Task.ID]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}

func filterFeatureTasksByAttrs(tasks []*models.ViewerTaskWithRelationships, opts FeatureTaskOptions) []*models.ViewerTaskWithRelationships {
	filtered := make([]*models.ViewerTaskWithRelationships, 0, len(tasks))
	for _, t := range tasks {
		if opts.Status != "" && !strings.EqualFold(string(t.Status), opts.Status) {
			continue
		}
		if opts.Agent != "" && (t.AgentType == nil || !strings.EqualFold(*t.AgentType, opts.Agent)) {
			continue
		}
		if opts.Blocked != nil && (*opts.Blocked != (t.BlockedReason != nil)) {
			continue
		}
		filtered = append(filtered, t)
	}
	return filtered
}

func paginateFeatureTasks(tasks []*models.ViewerTaskWithRelationships, offset, limit int) []*models.ViewerTaskWithRelationships {
	if offset < 0 {
		offset = 0
	}
	if offset >= len(tasks) {
		return nil
	}
	end := min(offset+limit, len(tasks))
	return tasks[offset:end]
}

func (s *ViewerService) buildViewerTasks(filtered []*models.ViewerTaskWithRelationships) []*ViewerTask {
	taskSvc := s.workflowSvc.ForLevel(workflow.LevelTask)
	viewerTasks := make([]*ViewerTask, 0, len(filtered))
	for _, t := range filtered {
		meta := taskSvc.GetStatusMetadata(string(t.Status))
		viewerTasks = append(viewerTasks, &ViewerTask{
			Task: t.Task, StatusColor: colorOrGray(meta.Color), StatusPhase: phaseOrUnknown(meta.Phase),
			Relationships: parseViewerRelationships(t.RelationshipsJSON), Tags: []string{}, // ADR-F06-2: always non-nil
		})
	}
	return viewerTasks
}

func (s *ViewerService) decorateViewerTaskTags(ctx context.Context, viewerTasks []*ViewerTask) {
	if s.tagSvc == nil || len(viewerTasks) == 0 {
		return
	}
	pageIDs := make([]int64, 0, len(viewerTasks))
	for _, t := range viewerTasks {
		pageIDs = append(pageIDs, t.Task.ID)
	}
	tagMap, err := s.tagSvc.AttachedTagNamesByIDs(ctx, models.EntityTypeTask, pageIDs)
	if err != nil {
		return // best-effort: Tags stay []string{}
	}
	for _, t := range viewerTasks {
		if tags, ok := tagMap[t.Task.ID]; ok {
			t.Tags = tags
		}
		if t.Tags == nil {
			t.Tags = []string{}
		}
	}
}

// canonicalProjectRoot holds the absolute and EvalSymlinks-resolved forms of
// the project root used by viewer folder operations.
type canonicalProjectRoot struct {
	absPath   string
	canonical string
}

// resolvedProjectPath is a project-relative path after canonical resolution.
// Exists is false when the requested target is unavailable, including through
// a dangling symlink.
type resolvedProjectPath struct {
	canonical string
	exists    bool
}

// canonicalProjectRoot resolves the service project root once for a folder
// operation. Callers must use isContained before exposing or reading a target.
func (s *ViewerService) canonicalProjectRoot(operation string) (canonicalProjectRoot, error) {
	absPath, err := filepath.Abs(s.projectRoot)
	if err != nil {
		return canonicalProjectRoot{}, fmt.Errorf("%s: failed to resolve project root: %w", operation, err)
	}
	canonical, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return canonicalProjectRoot{}, fmt.Errorf("%s: failed to canonicalize project root: %w", operation, err)
	}
	return canonicalProjectRoot{absPath: absPath, canonical: canonical}, nil
}

// resolveRelativePath resolves a project-relative target. Missing targets are
// resolved through their deepest existing ancestor so callers can still apply
// containment checks before treating them as unavailable.
func (r canonicalProjectRoot) resolveRelativePath(relativePath string) (resolvedProjectPath, error) {
	absPath := filepath.Join(r.absPath, filepath.Clean(relativePath))
	canonical, err := filepath.EvalSymlinks(absPath)
	if err == nil {
		return resolvedProjectPath{canonical: canonical, exists: true}, nil
	}
	if !os.IsNotExist(err) {
		return resolvedProjectPath{}, fmt.Errorf("canonicalize target: %w", err)
	}
	return r.resolveMissingPath(absPath)
}

// resolveMissingPath rebuilds a missing target under its canonical existing
// ancestor. This preserves symlink resolution for missing descendants.
func (r canonicalProjectRoot) resolveMissingPath(absPath string) (resolvedProjectPath, error) {
	ancestor, err := deepestExistingAncestor(absPath)
	if err != nil {
		return resolvedProjectPath{}, err
	}
	ancestorCanonical, err := filepath.EvalSymlinks(ancestor)
	if os.IsNotExist(err) {
		// Lstat identifies a dangling symlink as an existing ancestor, while
		// EvalSymlinks correctly reports that its target is unavailable. Treat
		// both the link and any descendant as unavailable so folder browsing
		// retains its stable empty-result contract. A resolvable symlink still
		// reaches the containment check below its caller and therefore cannot
		// escape the project root. Rebase the unavailable placeholder under the
		// canonical root so it shares the namespace used by containment checks
		// when the configured project root is itself a symlink.
		relative, relErr := filepath.Rel(r.absPath, absPath)
		if relErr != nil {
			return resolvedProjectPath{}, fmt.Errorf("resolve unavailable target relative to project root: %w", relErr)
		}
		return resolvedProjectPath{canonical: filepath.Join(r.canonical, relative)}, nil
	}
	if err != nil {
		return resolvedProjectPath{}, fmt.Errorf("canonicalize existing ancestor: %w", err)
	}
	remainder, err := filepath.Rel(ancestor, absPath)
	if err != nil {
		return resolvedProjectPath{}, fmt.Errorf("resolve missing target: %w", err)
	}
	return resolvedProjectPath{canonical: filepath.Join(ancestorCanonical, remainder)}, nil
}

// deepestExistingAncestor returns the nearest existing path at or above path.
func deepestExistingAncestor(path string) (string, error) {
	for {
		_, err := os.Lstat(path)
		if err == nil {
			return path, nil
		}
		if !os.IsNotExist(err) {
			return "", fmt.Errorf("inspect path %q: %w", path, err)
		}
		parent := filepath.Dir(path)
		if parent == path {
			return "", fmt.Errorf("could not find existing ancestor for %q", path)
		}
		path = parent
	}
}

// navFolder describes one candidate response item before path validation.
type navFolder struct {
	id, label, path, source string
}

// buildNavFolder validates a folder candidate and returns an empty rejection
// reason when it is safe to expose. Containment remains single-sourced in
// isContained.
func buildNavFolder(root canonicalProjectRoot, candidate navFolder) (NavFolder, string, error) {
	path := strings.TrimSpace(candidate.path)
	if path == "" {
		return NavFolder{}, "path is empty", nil
	}
	if filepath.IsAbs(path) {
		return NavFolder{}, "path is absolute", nil
	}
	cleanPath := filepath.Clean(path)
	resolved, err := root.resolveRelativePath(cleanPath)
	if err != nil {
		return NavFolder{}, "", err
	}
	if !isContained(root.canonical, resolved.canonical) {
		return NavFolder{}, "path escapes project root", nil
	}
	if resolved.exists {
		info, err := os.Stat(resolved.canonical)
		if err != nil {
			return NavFolder{}, "", fmt.Errorf("inspect folder target: %w", err)
		}
		if !info.IsDir() {
			return NavFolder{}, "path is not a directory", nil
		}
	}
	cleanPath = filepath.ToSlash(cleanPath)
	label := candidate.label
	if label == "" {
		base := filepath.Base(cleanPath)
		label = strings.ToUpper(base[:1]) + base[1:]
	}
	return NavFolder{ID: candidate.id, Label: label, Path: cleanPath, Source: candidate.source, Exists: resolved.exists}, "", nil
}

// NavFolders returns the fixed documentation folders followed by valid
// user-configured folders. It validates every candidate against the canonical
// project root immediately before exposing it to the viewer.
func (s *ViewerService) NavFolders(ctx context.Context) (*NavFoldersResponse, error) {
	_ = ctx

	root, err := s.canonicalProjectRoot("nav folders")
	if err != nil {
		return nil, err
	}

	response := &NavFoldersResponse{Folders: make([]NavFolder, 0, 2+len(s.browsableFolders))}
	for _, candidate := range []navFolder{
		{id: "architecture", label: "Architecture", path: "docs/architecture", source: "builtin"},
		{id: "product", label: "Product", path: "docs/product", source: "builtin"},
	} {
		folder, rejected, err := buildNavFolder(root, candidate)
		if err != nil {
			return nil, fmt.Errorf("nav folders: validate built-in %q: %w", candidate.path, err)
		}
		if rejected != "" {
			return nil, fmt.Errorf("nav folders: built-in %q rejected: %s", candidate.path, rejected)
		}
		response.Folders = append(response.Folders, folder)
	}
	for _, folder := range s.browsableFolders {
		candidate := navFolder{id: filepath.ToSlash(filepath.Clean(strings.TrimSpace(folder.Path))), label: folder.Label, path: folder.Path, source: "config"}
		if isDeniedNavFolder(root, candidate.path, s.authTokenFile) {
			slog.Warn("viewer nav folder rejected", "path", folder.Path, "reason", "path is denied by scope policy")
			continue
		}
		responseFolder, rejected, err := buildNavFolder(root, candidate)
		if err != nil {
			slog.Warn("viewer nav folder rejected", "path", folder.Path, "reason", err.Error())
			continue
		}
		if rejected != "" {
			slog.Warn("viewer nav folder rejected", "path", folder.Path, "reason", rejected)
			continue
		}
		response.Folders = append(response.Folders, responseFolder)
	}
	return response, nil
}

// readFolderEntries reads a canonical directory. A directory that disappears
// after path resolution is reported as unavailable rather than an error.
func readFolderEntries(canonicalPath string) ([]os.DirEntry, bool, error) {
	entries, err := os.ReadDir(canonicalPath)
	if err == nil {
		return entries, true, nil
	}
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	return nil, false, fmt.Errorf("read directory %q: %w", canonicalPath, err)
}

// folderFileEntries converts pre-filtered directory entries into viewer response DTOs.
// Sensitive paths and denied symlinks are filtered by filterDeniedDirEntries before calling this.
func folderFileEntries(relDir string, entries []os.DirEntry) []*FolderFileEntry {
	result := make([]*FolderFileEntry, 0, len(entries))
	for _, entry := range entries {
		entryPath := filepath.ToSlash(filepath.Join(relDir, entry.Name()))
		response := &FolderFileEntry{
			Name:  entry.Name(),
			Path:  entryPath,
			IsDir: entry.IsDir(),
		}
		if !response.IsDir {
			if info, err := entry.Info(); err == nil {
				size := info.Size()
				response.Size = &size
			} else {
				// Keep a browseable entry when a concurrent filesystem change makes
				// optional metadata unavailable; the JSON contract omits Size.
				_ = err
			}
		}
		result = append(result, response)
	}
	return result
}

// emptyFolderFiles returns the stable empty-directory response contract.
func emptyFolderFiles(relPath string) *FolderFilesResponse {
	return &FolderFilesResponse{DirPath: relPath, Entries: []*FolderFileEntry{}}
}

// FolderFiles lists the immediate children of the directory at relPath within the project root.
// It performs root containment and sensitive-path denylist enforcement.
// Returns a SecurityError if relPath escapes projectRoot or matches a denied path.
func (s *ViewerService) FolderFiles(ctx context.Context, relPath string) (*FolderFilesResponse, error) {
	_ = ctx
	return s.listScopedFolderFiles(relPath)
}
