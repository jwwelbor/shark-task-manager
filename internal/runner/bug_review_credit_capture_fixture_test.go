package runner

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gaterun"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/require"
)

// fixtureCurrentCapture models the parent's immutable unit declaration. It
// does not replace the predecessor or history checks exercised by each test.
func (f *creditFixture) fixtureCurrentCapture(packet []byte) gatepersist.Request {
	f.t.Helper()
	f.seq++
	run := fmt.Sprintf("current-%d", f.seq)
	dir, err := gaterun.RunDir(f.root, run)
	require.NoError(f.t, err)
	req := gatepersist.Request{RunDir: dir, RunID: run, EntityKey: "B001", EntityType: models.EntityTypeBug}
	var angles map[string]bugAngle
	if json.Unmarshal(packet, &angles) != nil {
		return req
	}
	units := map[string][]bugCarriedUnit{}
	var chosen *bugCarriedUnit
	for angle, value := range angles {
		for _, unit := range value.CarriedUnits {
			if unit.Version == 2 {
				units[angle] = append(units[angle], unit)
				copy := unit
				chosen = &copy
			}
		}
	}
	if chosen == nil {
		return req
	}
	data, err := json.Marshal(units)
	require.NoError(f.t, err)
	_, err = gaterun.CreateCaptureUnits(dir, data)
	require.NoError(f.t, err)
	h, git := strings.Repeat("a", 64), strings.Repeat("b", 40)
	receipt := gaterun.CaptureReceipt{Version: 1, RunID: run, EntityKey: "B001", EntityType: "bug", SessionID: "fixture", Gate: "code_review", SourceStatus: "code_review", SourceRoot: f.root, CandidateRoot: f.root, SourceCommit: git, CandidateCommit: git, CandidateTree: git, Baseline: git, PlanDigest: h, ScopeDigest: h, PathsDigest: h, UnitsDigest: coverageDigest(data), IndexDigest: h, InventoryDigest: h, PredecessorRun: chosen.PredecessorRun, PredecessorOperation: chosen.PredecessorOperation, PredecessorCommit: chosen.PredecessorCommit, PredecessorTree: git, PredecessorSource: git}
	_, err = gaterun.CreateCaptureReceipt(dir, receipt)
	require.NoError(f.t, err)
	return req
}
