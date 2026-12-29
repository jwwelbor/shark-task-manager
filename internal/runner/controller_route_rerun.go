// Phase 2 partway review/QA/approval rerun eligibility, clean-tree guard
// (reusing review_status.go), and persisted-gate guard (REQ-F-020, REQ-F-021, TD-12).

package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

type rerunTreeSnapshot struct {
	root          string
	head          string
	headRef       string
	status        []byte
	indexEntries  []byte
	cachedDiff    []byte
	diff          []byte
	untracked     []string
	untrackedHash string
}

func isRerunnableStep(action *config.PopulatedAction, wfSvc *workflow.Service, entityType, status string) bool {
	if action != nil && len(action.IndependentOf) > 0 {
		return true
	}
	if wfSvc == nil || status == "" {
		return false
	}
	level := wfSvc
	if entityType != "" {
		level = wfSvc.ForLevel(entityType)
	}
	return strings.EqualFold(level.GetStatusMetadata(status).Phase, "qa")
}

func formatRouteBlockError(block *routing.RouteBlock) string {
	if block == nil {
		return ""
	}
	if block.Detail == "" {
		return block.Reason
	}
	return fmt.Sprintf("%s: %s", block.Reason, block.Detail)
}

func canRerunPartwayFailure(
	ctx context.Context,
	c *RunController,
	stage spawnStage,
	stepInfo *services.NextStatusInfo,
	before *rerunTreeSnapshot,
	hasMoreCandidates bool,
) bool {
	if !hasMoreCandidates || before == nil {
		return false
	}
	if hasPersistedGateResult(ctx, c, stage, stepInfo) {
		return false
	}
	after, err := captureRerunTreeSnapshot(ctx, stage.opts)
	if err != nil {
		return false
	}
	return rerunTreeUnchanged(before, after)
}

func rerunHeadEqual(before, after *rerunTreeSnapshot) bool {
	return before.root == after.root &&
		before.head == after.head &&
		before.headRef == after.headRef
}

func rerunUntrackedEqual(before, after *rerunTreeSnapshot) bool {
	return slices.Equal(before.untracked, after.untracked) &&
		before.untrackedHash == after.untrackedHash
}

func rerunTreeUnchanged(before, after *rerunTreeSnapshot) bool {
	if before == nil || after == nil {
		return false
	}
	return rerunHeadEqual(before, after) &&
		bytes.Equal(before.status, after.status) &&
		bytes.Equal(before.indexEntries, after.indexEntries) &&
		bytes.Equal(before.cachedDiff, after.cachedDiff) &&
		bytes.Equal(before.diff, after.diff) &&
		rerunUntrackedEqual(before, after)
}

func captureRerunTreeSnapshot(ctx context.Context, opts RunOptions) (*rerunTreeSnapshot, error) {
	dir := rerunCheckDir(opts)
	if dir == "" {
		return nil, fmt.Errorf("working directory unavailable")
	}
	topOut, err := rerunGitRunner(ctx, dir)("rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(strings.TrimSpace(string(topOut)))
	if err != nil {
		return nil, err
	}
	rootGit := rerunGitRunner(ctx, root)
	projectRel := rerunProjectRel(root, opts.ProjectRoot)
	prefix, err := reviewRuntimePrefix(projectRel)
	if err != nil {
		return nil, err
	}
	worktrees, err := reviewWorktreePrefixes(root, projectRel, rootGit)
	if err != nil {
		return nil, err
	}
	return buildRerunSnapshot(root, projectRel, prefix, worktrees, rootGit)
}

var rerunDiffArgs = []string{"diff", "--binary", "--full-index", "--no-ext-diff", "--no-textconv"}

func buildRerunSnapshot(root, projectRel, prefix string, worktrees []string, runGit bugGitRunner) (*rerunTreeSnapshot, error) {
	statusRaw, err := runGit("status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return nil, err
	}
	filteredStatus, err := filterReviewStatus(statusRaw, prefix, worktrees...)
	if err != nil {
		return nil, err
	}
	untracked, err := untrackedOutsideRunner(root, projectRel, runGit)
	if err != nil {
		return nil, err
	}
	slices.Sort(untracked)
	indexEntries, cachedDiff, diffOut, err := snapshotRerunTracked(runGit)
	if err != nil {
		return nil, err
	}
	head, headRef, err := snapshotRerunHead(runGit)
	if err != nil {
		return nil, err
	}
	uHash, err := hashUntrackedOutsideRunner(root, untracked)
	if err != nil {
		return nil, err
	}
	return &rerunTreeSnapshot{
		root:          root,
		head:          head,
		headRef:       headRef,
		status:        filteredStatus,
		indexEntries:  indexEntries,
		cachedDiff:    cachedDiff,
		diff:          diffOut,
		untracked:     untracked,
		untrackedHash: uHash,
	}, nil
}

func snapshotRerunTracked(runGit bugGitRunner) (indexEntries, cachedDiff, diffOut []byte, err error) {
	flags, err := runGit("ls-files", "-v", "-z")
	if err != nil {
		return nil, nil, nil, err
	}
	if err := rejectHiddenIndexFlags(flags); err != nil {
		return nil, nil, nil, err
	}
	indexEntries, err = runGit("ls-files", "-s", "-z")
	if err != nil {
		return nil, nil, nil, err
	}
	cachedDiff, err = runGit(append(slices.Clone(rerunDiffArgs), "--cached")...)
	if err != nil {
		return nil, nil, nil, err
	}
	diffOut, err = runGit(rerunDiffArgs...)
	if err != nil {
		return nil, nil, nil, err
	}
	return indexEntries, cachedDiff, diffOut, nil
}

func snapshotRerunHead(runGit bugGitRunner) (string, string, error) {
	refOut, refErr := runGit("symbolic-ref", "-q", "HEAD")
	if refErr != nil && !exitedWith(refErr, 1) {
		return "", "", refErr
	}
	headRef := strings.TrimSpace(string(refOut))
	headOut, headErr := runGit("rev-parse", "--verify", "-q", "HEAD")
	if headErr != nil {
		if exitedWith(headErr, 1) && headRef != "" {
			return "", headRef, nil
		}
		return "", "", headErr
	}
	return strings.TrimSpace(string(headOut)), headRef, nil
}

func rerunCheckDir(opts RunOptions) string {
	if opts.WorkingDir != "" {
		return opts.WorkingDir
	}
	if opts.ProjectRoot != "" {
		return opts.ProjectRoot
	}
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return cwd
}

func rerunProjectRel(repoRoot, projectRoot string) string {
	if projectRoot == "" {
		return "."
	}
	absProject, err := filepath.Abs(projectRoot)
	if err != nil {
		return "."
	}
	resolved, err := filepath.EvalSymlinks(absProject)
	if err != nil {
		return "."
	}
	rel, err := filepath.Rel(repoRoot, resolved)
	if err != nil || !filepath.IsLocal(rel) {
		return "."
	}
	return filepath.ToSlash(rel)
}

func rerunGitRunner(ctx context.Context, dir string) bugGitRunner {
	return func(args ...string) ([]byte, error) {
		cmd := gitutil.Command(ctx, append([]string{"-c", "core.fsmonitor=false", "-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
		return cmd.Output()
	}
}

func hashUntrackedOutsideRunner(root string, names []string) (string, error) {
	return hashUntrackedOutsideRunnerWithLimits(root, names, defaultCandidateLimits)
}

func hashUntrackedOutsideRunnerWithLimits(root string, names []string, limits candidateLimits) (string, error) {
	if len(names) == 0 {
		return "", nil
	}
	if len(names) > limits.untracked {
		return "", fmt.Errorf("%w: more than %d untracked files", errCandidateTooLarge, limits.untracked)
	}
	confined, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	// Closing a read-only directory handle cannot affect the snapshot hash.
	defer func() { _ = confined.Close() }()
	h := sha256.New()
	remaining := limits.totalBytes
	for _, name := range names {
		if err := hashUntrackedEntry(h, confined, name, limits.fileBytes, &remaining); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashUntrackedEntry(h hash.Hash, confined *os.Root, name string, fileLimit int64, remaining *int64) error {
	info, err := confined.Lstat(name)
	if err != nil {
		return err
	}
	writeFramedHashField(h, []byte(name))
	if info.Mode()&os.ModeSymlink != 0 {
		_, target, err := bugInventoryLink(confined, name, info)
		if err != nil {
			return err
		}
		writeFramedHashField(h, []byte("link"))
		writeFramedHashField(h, target)
		return nil
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unsupported untracked file type for %q", name)
	}
	return hashUntrackedRegularFile(h, confined, name, info, fileLimit, remaining)
}

type untrackedInventoryFile interface {
	io.ReadCloser
	Stat() (os.FileInfo, error)
}

var openUntrackedInventoryFile = func(root *os.Root, name string, original os.FileInfo) (untrackedInventoryFile, error) {
	return bugOpenVerifiedInventoryFile(root, name, original)
}

func hashUntrackedRegularFile(h hash.Hash, confined *os.Root, name string, info os.FileInfo, fileLimit int64, remaining *int64) error {
	f, err := openUntrackedInventoryFile(confined, name, info)
	if err != nil {
		return err
	}
	// Closing a read-only descriptor cannot affect the verified digest.
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	size := st.Size()
	if !st.Mode().IsRegular() || size < 0 {
		return fmt.Errorf("unsupported untracked file state for %q", name)
	}
	if size > fileLimit || size > *remaining {
		return errCandidateTooLarge
	}
	writeFramedHashField(h, []byte("file:"+strconv.FormatBool(st.Mode()&0o111 != 0)))
	if err := streamFramedReaderHash(h, f, size); err != nil {
		return fmt.Errorf("hash untracked %q: %w", name, err)
	}
	*remaining -= size
	return nil
}

func streamFramedReaderHash(h hash.Hash, r io.Reader, expectedSize int64) error {
	if expectedSize < 0 {
		return fmt.Errorf("invalid negative file size %d", expectedSize)
	}
	writeFramedHashLen(h, uint64(expectedSize))
	copied, err := io.CopyN(h, r, expectedSize)
	if err != nil || copied != expectedSize {
		return fmt.Errorf("short read (%d/%d): %w", copied, expectedSize, err)
	}
	extra, extraErr := io.CopyN(io.Discard, r, 1)
	if extra > 0 {
		return fmt.Errorf("file grew past %d bytes during snapshot", expectedSize)
	}
	if extraErr != nil && !errors.Is(extraErr, io.EOF) {
		return fmt.Errorf("verify eof: %w", extraErr)
	}
	return nil
}

func writeFramedHashLen(h hash.Hash, n uint64) {
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], n)
	// hash.Hash.Write is documented never to return an error.
	_, _ = h.Write(length[:])
}

func writeFramedHashField(h hash.Hash, data []byte) {
	writeFramedHashLen(h, uint64(len(data)))
	// hash.Hash.Write is documented never to return an error.
	_, _ = h.Write(data)
}

// hasPersistedGateResult reports whether a gate_result_v1 step already has a
// persisted gate record (either a gatepersist summary note or a run-directory
// gate artifact file) so Phase 2 reruns never relaunch it (REQ-F-021, B120).
func hasPersistedGateResult(ctx context.Context, c *RunController, stage spawnStage, stepInfo *services.NextStatusInfo) bool {
	if dispatchResultContract(stepInfo) != resultContractGateResultV1 {
		return false
	}
	runIDs := candidateGateRunIDs(stage)
	if hasPersistedGateSummaryNote(ctx, c, stage, runIDs) {
		return true
	}
	return hasPersistedGateRunFile(stage.opts.ProjectRoot, runIDs)
}

func candidateGateRunIDs(stage spawnStage) []string {
	if stage.opts.RunID == "" {
		return nil
	}
	stageID := gateStageRunID(stage.opts.RunID, stage.key, stage.stageN)
	if stageID == stage.opts.RunID {
		return []string{stageID}
	}
	return []string{stageID, stage.opts.RunID}
}

func hasPersistedGateSummaryNote(ctx context.Context, c *RunController, stage spawnStage, runIDs []string) bool {
	if len(runIDs) == 0 || c.gateIngest == nil || c.gateIngest.Coordinator == nil || c.gateIngest.Coordinator.NoteReader == nil {
		return false
	}
	notes, err := c.gateIngest.Coordinator.NoteReader.ListNotes(ctx, models.EntityType(stage.opts.EntityType), stage.key, []string{"review"})
	if err != nil {
		return true // fail closed if persisted notes cannot be read
	}
	for _, id := range runIDs {
		_, exists, findErr := gatepersist.FindRunSummaryNote(notes, id)
		if findErr != nil || exists {
			return true
		}
	}
	return false
}

func hasPersistedGateRunFile(projectRoot string, runIDs []string) bool {
	if projectRoot == "" || len(runIDs) == 0 {
		return false
	}
	for _, id := range runIDs {
		dir := filepath.Join(projectRoot, ".shark", "runs", id)
		for _, name := range []string{"result.json", "operation-state.json"} {
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil || !errors.Is(err, os.ErrNotExist) {
				return true
			}
		}
	}
	return false
}
