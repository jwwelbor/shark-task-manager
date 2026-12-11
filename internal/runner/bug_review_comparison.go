package runner

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"sort"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/gitutil"
)

// reviewComparison lasts for one preview or admission, never across runs.
type reviewComparison struct {
	ctx                                     context.Context
	req                                     gatepersist.Request
	scope                                   bugCandidateScope
	loaded                                  bool
	receipt                                 *gaterun.CaptureReceipt
	units                                   previewProposals
	manifestErr                             error
	ancestry                                map[string]error
	trees                                   map[string]map[string]string
	treeErrors                              map[string]error
	paths                                   []string
	manifestReads, ancestryReads, treeReads int
}

func newReviewComparison(ctx context.Context, req gatepersist.Request, scope bugCandidateScope, units []bugCarriedUnit) *reviewComparison {
	paths := map[string]bool{}
	for _, unit := range units {
		paths[string(unit.Path)] = true
		for _, input := range unit.Inputs {
			paths[input] = true
		}
	}
	ordered := make([]string, 0, len(paths))
	for path := range paths {
		ordered = append(ordered, path)
	}
	sort.Strings(ordered)
	return &reviewComparison{ctx: ctx, req: req, scope: scope, ancestry: map[string]error{}, trees: map[string]map[string]string{}, treeErrors: map[string]error{}, paths: ordered}
}

func (c *reviewComparison) usePreview(preloaded []previewCapture) {
	if len(preloaded) != 0 {
		c.loaded, c.receipt, c.units = true, preloaded[0].receipt, preloaded[0].units
	}
}

func (c *reviewComparison) declared(angle string, unit bugCarriedUnit) error {
	if unit.Version != 2 {
		return nil
	}
	if !c.loaded {
		c.loadManifest()
	}
	if c.manifestErr != nil {
		return c.manifestErr
	}
	if c.receipt == nil {
		return nil
	}
	if unit.PredecessorRun != c.receipt.PredecessorRun || unit.PredecessorOperation != c.receipt.PredecessorOperation || unit.PredecessorCommit != c.receipt.PredecessorCommit {
		return fmt.Errorf("carried unit predecessor differs from parent capture")
	}
	if declared, ok := c.units[angle][string(unit.Path)]; !ok || !reflect.DeepEqual(declared, unit) {
		return fmt.Errorf("carried unit is not parent declared")
	}
	return nil
}

func (c *reviewComparison) loadManifest() {
	c.loaded = true
	c.manifestReads++
	var exists bool
	c.receipt, exists, c.manifestErr = gaterun.ReadCaptureReceipt(c.req.RunDir)
	if c.manifestErr == nil && !exists {
		c.manifestErr = requireAppliedLegacyCredit(c.req)
	}
	if c.manifestErr == nil && exists {
		c.units, c.manifestErr = loadPreviewUnits(c.req.RunDir, c.receipt)
	}
}

func (c *reviewComparison) verifyAncestry(pred *bugPredecessor, version int) error {
	key := fmt.Sprintf("%d/%s/%s", version, pred.scope.CandidateCommit, pred.scope.CandidateTree)
	if err, ok := c.ancestry[key]; ok {
		return err
	}
	c.ancestryReads++
	err := verifyCarryAncestry(c.ctx, c.req, pred, c.scope, version)
	c.ancestry[key] = err
	return err
}

func (c *reviewComparison) entries(tree string) (map[string]string, error) {
	if entries, ok := c.trees[tree]; ok {
		return entries, c.treeErrors[tree]
	}
	entries := map[string]string{}
	c.trees[tree] = entries
	c.treeReads++
	observeReviewWork(c.ctx, reviewWorkEvent{kind: "tree-read", run: c.req.RunID, phase: c.req.Gate, tree: tree})
	if !validGitHash(tree) {
		c.treeErrors[tree] = fmt.Errorf("invalid tree identity")
		return entries, c.treeErrors[tree]
	}
	repo, _, err := candidateRepository(c.ctx, bugEvidenceProject(c.req))
	if err == nil {
		var out []byte
		args := []string{"-c", "core.fsmonitor=false", "--literal-pathspecs", "-C", repo, "ls-tree", "-rtz", "--full-tree", tree, "--"}
		args = append(args, c.paths...)
		out, err = gitutil.Command(c.ctx, args...).Output()
		if err == nil {
			err = indexReviewTree(entries, out)
		}
	}
	if err != nil {
		c.treeErrors[tree] = fmt.Errorf("read tree entries: %w", err)
	}
	return entries, c.treeErrors[tree]
}

func indexReviewTree(entries map[string]string, data []byte) error {
	for len(data) > 0 {
		end := bytes.IndexByte(data, 0)
		if end < 0 {
			return fmt.Errorf("invalid tree entry")
		}
		record := data[:end]
		sep := bytes.IndexByte(record, '\t')
		if sep < 0 || sep == len(record)-1 {
			return fmt.Errorf("invalid tree entry")
		}
		entries[string(record[sep+1:])] = string(record[:sep])
		data = data[end+1:]
	}
	return nil
}

// sameCarried requires object evidence for every declared input, whatever the
// credit version; two trees that both lack an input prove nothing about it.
func (c *reviewComparison) sameCarried(a, b string, unit bugCarriedUnit) error {
	if err := c.sameEntries(a, b, unit.Inputs, true); err != nil {
		return err
	}
	return c.sameEntries(a, b, append([]string{string(unit.Path)}, unit.Inputs...), unit.Version == 2)
}

func (c *reviewComparison) sameEntries(a, b string, paths []string, requirePresent ...bool) error {
	first, err := c.entries(a)
	if err != nil {
		return err
	}
	second, err := c.entries(b)
	if err != nil {
		return err
	}
	for _, path := range paths {
		_, firstExists := first[path]
		_, secondExists := second[path]
		if len(requirePresent) != 0 && requirePresent[0] && (!firstExists || !secondExists) {
			return fmt.Errorf("%q has no tree entry in the predecessor or candidate", path)
		}
		if first[path] != second[path] {
			return fmt.Errorf("%q differs between the predecessor and candidate trees", path)
		}
	}
	return nil
}
