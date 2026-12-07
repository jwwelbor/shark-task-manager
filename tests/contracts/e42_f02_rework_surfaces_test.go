package contracts

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/runner"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

// E42-F02 T003 live CLI contracts: one persisted rework stop decision is
// reported by `shark next`, `shark run`, `shark run --apply-result` and the
// shipped Rider pre-claim block, and a pause never claims or launches.

type reworkStopDecision struct {
	ShouldPause     bool     `json:"should_pause"`
	Reason          string   `json:"reason"`
	Gate            string   `json:"gate"`
	CurrentBlockers []string `json:"current_blockers"`
	PriorBlockers   []string `json:"prior_blockers"`
	Diagnostic      string   `json:"diagnostic"`
}

type reworkStopNext struct {
	Action     string              `json:"action"`
	Status     string              `json:"status"`
	Prompt     string              `json:"prompt"`
	ReworkStop *reworkStopDecision `json:"rework_stop"`
}

// next runs the real keyed `shark next` and decodes its dispatch response.
func (f reworkStopFixture) next(t *testing.T) reworkStopNext {
	t.Helper()
	var resp reworkStopNext
	out := f.shark(t, "next", f.key)
	require.NoError(t, json.Unmarshal(out, &resp), string(out))
	return resp
}

// claimSequence is the AUTOINCREMENT high-water mark of entity_claims. A claim
// row is deleted on release, so only the sequence proves no claim was taken.
func (f reworkStopFixture) claimSequence(t *testing.T) int64 {
	t.Helper()
	db, err := sql.Open("sqlite", f.db)
	require.NoError(t, err)
	defer db.Close()
	var seq int64
	err = db.QueryRow(`SELECT seq FROM sqlite_sequence WHERE name = 'entity_claims'`).Scan(&seq)
	if err == sql.ErrNoRows {
		return 0
	}
	require.NoError(t, err)
	return seq
}

func (f reworkStopFixture) currentStatus(t *testing.T) string {
	t.Helper()
	var entity struct {
		Status string `json:"status"`
	}
	out := f.shark(t, "get", f.key)
	require.NoError(t, json.Unmarshal(out, &entity), string(out))
	return entity.Status
}

// riderReworkStop runs the shipped Rider pre-claim block against the real CLI
// and returns its output. The block must stop before any claim.
func (f reworkStopFixture) riderReworkStop(t *testing.T) (string, error) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "..", "skills", "shark-rider", "verbs", "run.md"))
	require.NoError(t, err)
	section := strings.SplitN(string(body), "### Rework stop before claim", 2)
	require.Len(t, section, 2, "run.md must ship the Rider rework stop block")
	chunks := strings.SplitN(section[1], "```bash", 2)
	require.Len(t, chunks, 2)
	block := strings.ReplaceAll(strings.SplitN(chunks[1], "```", 2)[0], "{KEY}", f.key)
	wrapper := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nexec %q \"$@\" --db %q\n", f.binary, f.db)
	require.NoError(t, os.WriteFile(filepath.Join(wrapper, "shark"), []byte(script), 0o700))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-c", block+"\necho RIDER_CONTINUES_TO_CLAIM")
	cmd.Dir = f.project
	cmd.Env = append(os.Environ(), "PATH="+wrapper+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// TestTC006ReworkPauseConsistentAcrossNextRunApplyResultAndRider pins AC-006
// for a bug and a tech-debt item: after a no-progress pause, next, a fresh run
// and Rider all report the same native decision and none claims or launches.
func TestTC006ReworkPauseConsistentAcrossNextRunApplyResultAndRider(t *testing.T) {
	binary := buildReworkStopBinary(t)
	for name, entity := range map[string]reworkStopEntity{"bug": reworkStopBug, "tech-debt": reworkStopTechDebt} {
		t.Run("TC-006 "+name+" pause survives across native surfaces and Rider", func(t *testing.T) {
			f := newReworkStopEntityFixture(t, binary, entity, "review", "", "")
			first := f.run(t, gateReply("fail", "a", "b"), gateReply("pass"), gateReply("fail", "a", "b"))
			require.Equal(t, reworkStopRun{Outcome: "paused", FinalStatus: entity.work, PauseReason: "no_progress", Calls: 3}, first)
			assertTC006PausedEverywhere(t, f, entity.work, "no_progress")
		})
		t.Run("TC-006 "+name+" apply-result reports the same decision", func(t *testing.T) {
			f := newReworkStopEntityFixture(t, binary, entity, "review", "", "")
			runTC006ApplyResult(t, f)
			assertTC006PausedEverywhere(t, f, entity.work, "no_progress")
		})
	}
	t.Run("TC-006 goal phase pause holds an auto-advance step", func(t *testing.T) {
		f := newReworkStopFixture(t, binary, "development", "", "")
		got := f.run(t, gateReply("replan", "goal-a"), gateReply("pass"))
		require.Equal(t, reworkStopRun{Outcome: "paused", FinalStatus: "draft", PauseReason: "goal_phase_change", Calls: 1}, got)
		assertTC006PausedEverywhere(t, f, "draft", "goal_phase_change")
	})
}

// assertTC006PausedEverywhere checks next, a fresh run and the Rider block
// against one persisted history, and proves none of them claimed or launched.
func assertTC006PausedEverywhere(t *testing.T, f reworkStopFixture, status, reason string) {
	t.Helper()
	before := f.claimSequence(t)

	resp := f.next(t)
	require.Equal(t, "pause", resp.Action)
	require.Empty(t, resp.Prompt, "a paused response carries no worker prompt")
	require.NotNil(t, resp.ReworkStop)
	require.True(t, resp.ReworkStop.ShouldPause)
	require.Equal(t, reason, resp.ReworkStop.Reason)
	require.Equal(t, status, f.currentStatus(t), "next must not auto-advance out of a pause")

	again := f.run(t, gateReply("pass"), gateReply("pass"), gateReply("pass"))
	require.Equal(t, reworkStopRun{Outcome: "paused", FinalStatus: status, PauseReason: reason, Calls: 0}, again, "a fresh run launches nothing")

	out, err := f.riderReworkStop(t)
	require.NoError(t, err, out)
	require.NotContains(t, out, "RIDER_CONTINUES_TO_CLAIM", "Rider must stop before claim")
	require.Contains(t, out, `"reason":"`+reason+`"`, "Rider reports the native decision verbatim")

	require.Equal(t, before, f.claimSequence(t), "no surface claimed the paused entity")
	require.Equal(t, status, f.currentStatus(t))
}

type tc006ApplyOutput struct {
	ToStatus   string              `json:"to_status"`
	ReworkStop *reworkStopDecision `json:"rework_stop"`
}

// claim takes the entity's lease and returns its session id.
func (f reworkStopFixture) claim(t *testing.T) string {
	t.Helper()
	var claim struct {
		SessionID string `json:"session_id"`
	}
	require.NoError(t, json.Unmarshal(f.shark(t, "claim", f.key, "--by", "e42f02"), &claim))
	require.NotEmpty(t, claim.SessionID)
	return claim.SessionID
}

// applyResult ingests one worker reply through the real `shark run
// --apply-result`, the Rider ingestion surface, under session.
func (f reworkStopFixture) applyResult(t *testing.T, session, runID, reply string) tc006ApplyOutput {
	t.Helper()
	path := filepath.Join(t.TempDir(), runID+".json")
	require.NoError(t, os.WriteFile(path, []byte(reply), 0o600))
	var out tc006ApplyOutput
	raw := f.shark(t, "run", f.key, "--apply-result", path, "--run-id", runID, "--session", session)
	require.NoError(t, json.Unmarshal(raw, &out), string(raw))
	require.NotNil(t, out.ReworkStop, "apply-result always reports the decision: %s", raw)
	return out
}

// runTC006ApplyResult drives the Rider ingestion surface through review fail,
// development pass and an identical review fail.
func runTC006ApplyResult(t *testing.T, f reworkStopFixture) {
	t.Helper()
	session := f.claim(t)
	apply := func(runID, reply string) tc006ApplyOutput { return f.applyResult(t, session, runID, reply) }
	first := apply("tc006-r1", gateReply("fail", "a", "b"))
	require.False(t, first.ReworkStop.ShouldPause, "a first rework is eligible")
	f.shark(t, "release", f.key, "--session", session)
	resp := f.next(t)
	require.Equal(t, "spawn_agent", resp.Action, "an eligible rework leaves the entity dispatchable")
	require.Nil(t, resp.ReworkStop, "a dispatchable response carries no rework_stop")
	session = f.claim(t)
	require.False(t, apply("tc006-r2", gateReply("pass")).ReworkStop.ShouldPause)
	third := apply("tc006-r3", gateReply("fail", "a", "b"))
	require.Equal(t, reworkStopDecision{ShouldPause: true, Reason: "no_progress", Gate: "review", CurrentBlockers: []string{"a", "b"}, PriorBlockers: []string{"a", "b"}}, *third.ReworkStop)
	f.shark(t, "release", f.key, "--session", session)
}

// TestTC006PauseDecisionIsBoundedAndSecretSafe pins REQ-NF-004: the decision
// lists a bounded number of blocker identities and never finding prose.
func TestTC006PauseDecisionIsBoundedAndSecretSafe(t *testing.T) {
	binary := buildReworkStopBinary(t)
	f := newReworkStopFixture(t, binary, "review", "", "")
	blockers := make([]string, 0, 30)
	for i := 0; i < 30; i++ {
		blockers = append(blockers, fmt.Sprintf("blocker-%02d-%s", i, strings.Repeat("x", 200)))
	}
	reply := strings.ReplaceAll(gateReply("fail", blockers...), " is open", " STATEMENT-PROSE-MARKER")
	got := f.run(t, reply, gateReply("pass"), reply)
	require.Equal(t, "no_progress", got.PauseReason)

	raw := string(f.shark(t, "next", f.key))
	require.NotContains(t, raw, "STATEMENT-PROSE-MARKER", "finding prose never leaves the gate record")
	var resp reworkStopNext
	require.NoError(t, json.Unmarshal([]byte(raw), &resp))
	require.NotNil(t, resp.ReworkStop)
	require.Len(t, resp.ReworkStop.CurrentBlockers, 20, "identities are capped")
	require.Equal(t, blockers[0], resp.ReworkStop.CurrentBlockers[0], "identities are listed in sorted order")
	cmd := exec.Command(f.binary, "run", f.key, "--db", f.db)
	cmd.Dir = f.project
	text, err := cmd.CombinedOutput()
	require.NoError(t, err, string(text))
	require.Contains(t, string(text), "no_progress", "text output names the same pause reason")
	require.NotContains(t, string(text), "STATEMENT-PROSE-MARKER")

	rider, err := f.riderReworkStop(t)
	require.NoError(t, err, rider)
	require.NotContains(t, rider, "STATEMENT-PROSE-MARKER", "Rider relays only the bounded decision")
	require.Equal(t, 40, strings.Count(rider, "blocker-"), "Rider relays at most 20 current and 20 prior identities")

	// run.log is Shark's own log of each run. Worker transcripts and the gate
	// sidecar hold the raw reply by design and are not decision surfaces.
	logs, err := filepath.Glob(filepath.Join(f.project, ".shark", "runs", "*", "run.log"))
	require.NoError(t, err)
	require.NotEmpty(t, logs, "the runs wrote run.log")
	for _, path := range logs {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		require.NotContains(t, string(data), "STATEMENT-PROSE-MARKER", "run.log never carries finding prose: %s", path)
	}
}

// TestTC008ReworkStopGoldenPathForBugAndTechDebt pins AC-008 end to end for a
// bug and a tech-debt item: a shrinking set continues, an unchanged set pauses,
// the pause holds with no claim or launch, resume restores dispatch, a regrown
// (recurring) set pauses again, and the ceiling pauses a progressing loop.
func TestTC008ReworkStopGoldenPathForBugAndTechDebt(t *testing.T) {
	binary := buildReworkStopBinary(t)
	for name, entity := range map[string]reworkStopEntity{"bug": reworkStopBug, "tech-debt": reworkStopTechDebt} {
		t.Run("TC-008 "+name, func(t *testing.T) { runTC008GoldenPath(t, binary, entity) })
	}
}

func runTC008GoldenPath(t *testing.T, binary string, entity reworkStopEntity) {
	f := newReworkStopEntityFixture(t, binary, entity, "review", "", "")
	shrinkThenStall := f.run(t, gateReply("fail", "a", "b", "c"), gateReply("pass"), gateReply("fail", "a", "b"), gateReply("pass"), gateReply("fail", "a", "b"))
	require.Equal(t, reworkStopRun{Outcome: "paused", FinalStatus: entity.work, PauseReason: "no_progress", Calls: 5}, shrinkThenStall,
		"the shrinking rework launched again; the unchanged set paused before the next launch")
	assertTC006PausedEverywhere(t, f, entity.work, "no_progress")

	tc008Resume(t, f, "reviewed the stalled blockers")
	session := f.claim(t)
	require.Equal(t, "review", f.applyResult(t, session, "tc008-dev", gateReply("pass")).ToStatus)
	eligible := f.applyResult(t, session, "tc008-review", gateReply("fail", "x"))
	require.Equal(t, entity.work, eligible.ToStatus)
	require.False(t, eligible.ReworkStop.ShouldPause, "the first rework after resume is eligible")
	f.shark(t, "release", f.key, "--session", session)
	require.Equal(t, "spawn_agent", f.next(t).Action)

	// A blocker that returns after clearing is reported as no_progress: the
	// set did not shrink. The reason enum has no separate recurrence value.
	regrown := f.run(t, gateReply("pass"), gateReply("fail", "x", "y"))
	require.Equal(t, reworkStopRun{Outcome: "paused", FinalStatus: entity.work, PauseReason: "no_progress", Calls: 2}, regrown)
	assertTC006PausedEverywhere(t, f, entity.work, "no_progress")

	tc008Resume(t, f, "accepted the recurring blocker")
	ceiling := f.run(t, append([]string{gateReply("pass")}, shrinkingReviewLoop(5)...)...)
	require.Equal(t, reworkStopRun{Outcome: "paused", FinalStatus: entity.work, PauseReason: "rework_limit", Calls: 8}, ceiling,
		"three progressing reworks run under the default ceiling; the fourth never launches")
	assertTC006PausedEverywhere(t, f, entity.work, "rework_limit")
}

// tc008Resume records an operator resume and proves the entity is
// dispatchable again without its status changing.
func tc008Resume(t *testing.T, f reworkStopFixture, reason string) {
	t.Helper()
	status := f.currentStatus(t)
	f.shark(t, "status", "resume", f.key, "--reason", reason)
	resp := f.next(t)
	require.Equal(t, "spawn_agent", resp.Action, "resume makes the entity dispatchable")
	require.Nil(t, resp.ReworkStop)
	require.Equal(t, status, f.currentStatus(t), "resume does not move the entity")
}

// TestTC006RecurringAndUnknownEvidenceReachEveryCaller pins the spec reasons
// recurring_blocker and unknown_evidence on every caller for bug and tech
// debt: next, a fresh run and Rider pause without a claim or launch, and
// apply-result reports the decision beside its applied transition.
func TestTC006RecurringAndUnknownEvidenceReachEveryCaller(t *testing.T) {
	binary := buildReworkStopBinary(t)
	recurring := []string{gateReply("fail", "a", "b"), gateReply("pass"), gateReply("fail", "a"), gateReply("pass"), gateReply("fail", "a", "b")}
	for name, entity := range map[string]reworkStopEntity{"bug": reworkStopBug, "tech-debt": reworkStopTechDebt} {
		t.Run("TC-006 "+name+" recurring blocker in a live run", func(t *testing.T) {
			f := newReworkStopEntityFixture(t, binary, entity, "review", "", "")
			got := f.run(t, recurring...)
			require.Equal(t, reworkStopRun{Outcome: "paused", FinalStatus: entity.work, PauseReason: "recurring_blocker", Calls: 5}, got)
			assertTC006PausedEverywhere(t, f, entity.work, "recurring_blocker")
		})
		t.Run("TC-006 "+name+" recurring blocker through apply-result", func(t *testing.T) {
			f := newReworkStopEntityFixture(t, binary, entity, "review", "", "")
			session := f.claim(t)
			var last tc006ApplyOutput
			for i, reply := range recurring {
				last = f.applyResult(t, session, fmt.Sprintf("tc006-rec-%d", i), reply)
			}
			f.shark(t, "release", f.key, "--session", session)
			require.Equal(t, entity.work, last.ToStatus, "apply-result still reports the applied transition")
			require.Equal(t, reworkStopDecision{ShouldPause: true, Reason: "recurring_blocker", Gate: "review", CurrentBlockers: []string{"a", "b"}, PriorBlockers: []string{"a"}}, *last.ReworkStop)
			assertTC006PausedEverywhere(t, f, entity.work, "recurring_blocker")
		})
		t.Run("TC-006 "+name+" unreadable evidence pauses every caller", func(t *testing.T) {
			f := newReworkStopEntityFixture(t, binary, entity, "review", "", "")
			session := f.claim(t)
			require.False(t, f.applyResult(t, session, "tc006-unk", gateReply("fail", "a", "b")).ReworkStop.ShouldPause)
			f.shark(t, "release", f.key, "--session", session)
			dirs, err := filepath.Glob(filepath.Join(f.project, ".shark", "runs", "*tc006-unk*"))
			require.NoError(t, err)
			require.Len(t, dirs, 1, "the applied result has one sidecar run directory")
			require.NoError(t, os.RemoveAll(dirs[0]))
			assertTC006UnknownEvidence(t, f, entity.work)
		})
		t.Run("TC-006 "+name+" invalid config is unknown evidence after apply-result", func(t *testing.T) {
			f := newReworkStopEntityFixture(t, binary, entity, "review", "rework_limit: 0\n", "")
			session := f.claim(t)
			out := f.applyResult(t, session, "tc006-cfg", gateReply("fail", "a"))
			f.shark(t, "release", f.key, "--session", session)
			require.Equal(t, entity.work, out.ToStatus, "the transition was applied before the decision")
			require.True(t, out.ReworkStop.ShouldPause)
			require.Equal(t, "unknown_evidence", out.ReworkStop.Reason)
			assertTC006UnknownEvidence(t, f, entity.work)
		})
	}
}

// These corruption cases enter through persisted notes and sidecars, then use
// the same CLI preflight that runs before a worker claim or launch.
func TestTC006MalformedPersistedBlockerEvidencePausesBeforeClaim(t *testing.T) {
	binary := buildReworkStopBinary(t)
	for _, tc := range []struct {
		name string
		edit func(*testing.T, reworkStopFixture, string)
	}{
		{"malformed summary metadata", func(t *testing.T, f reworkStopFixture, runID string) {
			db, err := sql.Open("sqlite", f.db)
			require.NoError(t, err)
			defer db.Close()
			result, err := db.Exec(`UPDATE entity_notes SET metadata = '{"record_kind":"gate_summary"' WHERE metadata LIKE ? AND metadata LIKE ?`, "%"+runID+"%", "%\"record_kind\":\"gate_summary\"%")
			require.NoError(t, err)
			n, err := result.RowsAffected()
			require.NoError(t, err)
			require.EqualValues(t, 1, n)
		}},
		{"missing blocker identity in sidecar", func(t *testing.T, f reworkStopFixture, runID string) {
			dirs, err := filepath.Glob(filepath.Join(f.project, ".shark", "runs", "*"+runID+"*"))
			require.NoError(t, err)
			require.Len(t, dirs, 1)
			path := filepath.Join(dirs[0], "result.json")
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			var envelope map[string]any
			require.NoError(t, json.Unmarshal(data, &envelope))
			gate := envelope["gate_result"].(map[string]any)
			findings := gate["findings"].([]any)
			delete(findings[0].(map[string]any), "fingerprint")
			data, err = json.Marshal(envelope)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(path, data, 0o600))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReworkStopEntityFixture(t, binary, reworkStopBug, "review", "", "")
			const runID = "tc006-corr"
			session := f.claim(t)
			out := f.applyResult(t, session, runID, gateReply("fail", "blocker-a"))
			require.False(t, out.ReworkStop.ShouldPause)
			f.shark(t, "release", f.key, "--session", session)
			tc.edit(t, f, runID)
			beforeClaims, beforeStatus := f.claimSequence(t), f.currentStatus(t)
			resp := f.next(t)
			require.Equal(t, "pause", resp.Action)
			require.NotNil(t, resp.ReworkStop)
			require.Equal(t, "unknown_evidence", resp.ReworkStop.Reason)
			require.Equal(t, beforeClaims, f.claimSequence(t), "preflight must not claim")
			require.Equal(t, beforeStatus, f.currentStatus(t), "preflight must not advance status")
		})
	}
}

// A persisted semantic result may be replayed after an interrupted caller.
// It must remain one entry in the production rework window, so replay cannot
// change the blocker set or turn a progressing history into a stall.
func TestTC007ReplayingPersistedResultDoesNotChangeReworkWindow(t *testing.T) {
	binary := buildReworkStopBinary(t)
	f := newReworkStopEntityFixture(t, binary, reworkStopBug, "review", "", "")
	session := f.claim(t)
	const runID = "tc007-repl"
	reply := gateReply("fail", "blocker-a", "blocker-b")
	first := f.applyResult(t, session, runID, reply)
	require.False(t, first.ReworkStop.ShouldPause)
	before := f.readReworkWindow(t)
	require.Len(t, before, 1)
	require.Equal(t, map[string]struct{}{"blocker-a": {}, "blocker-b": {}}, before[0].Blockers)
	replayed := f.applyResult(t, session, runID, reply)
	require.False(t, replayed.ReworkStop.ShouldPause)
	after := f.readReworkWindow(t)
	require.Equal(t, before, after, "replay must neither add nor erase semantic history")
	f.shark(t, "release", f.key, "--session", session)
}

// A transient persistence failure after the immutable result sidecar is
// written is retried with the same operation identity. Only the successful
// semantic application enters the production blocker window.
func TestTC007InfrastructureRetryDoesNotAdvanceReworkWindow(t *testing.T) {
	binary := buildReworkStopBinary(t)
	f := newReworkStopEntityFixture(t, binary, reworkStopBug, "review", "", "")
	session := f.claim(t)
	const runID = "tc007-retry"
	reply := gateReply("fail", "blocker-a", "blocker-b")
	prior := f.applyResult(t, session, "tc007-prior", gateReply("fail", "blocker-a", "blocker-b", "blocker-c"))
	require.False(t, prior.ReworkStop.ShouldPause)
	f.shark(t, "release", f.key, "--session", session)
	require.Equal(t, "spawn_agent", f.next(t).Action)
	session = f.claim(t)
	toReview := f.applyResult(t, session, "tc007-return-to-review", gateReply("pass"))
	require.Equal(t, "review", toReview.ToStatus)
	before := f.readReworkWindow(t)
	require.Len(t, before, 1)
	require.Equal(t, map[string]struct{}{"blocker-a": {}, "blocker-b": {}, "blocker-c": {}}, before[0].Blockers)
	db, err := sql.Open("sqlite", f.db)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TRIGGER fail_e42_gate_summary BEFORE INSERT ON entity_notes
		WHEN NEW.metadata LIKE '%"record_kind":"gate_summary"%'
		BEGIN SELECT RAISE(ABORT, 'injected infrastructure failure'); END;`)
	require.NoError(t, err)
	require.NoError(t, db.Close())
	path := filepath.Join(t.TempDir(), runID+".json")
	require.NoError(t, os.WriteFile(path, []byte(reply), 0o600))
	failed := f.sharkFails(t, "run", f.key, "--apply-result", path, "--run-id", runID, "--session", session)
	require.Contains(t, failed, "injected infrastructure failure")
	require.Equal(t, before, f.readReworkWindow(t), "a failed persistence attempt must preserve earlier semantic blockers")
	dirs, err := filepath.Glob(filepath.Join(f.project, ".shark", "runs", "*"+runID+"*"))
	require.NoError(t, err)
	require.Len(t, dirs, 1, "the failed persistence attempt retains its bound result")
	persisted, err := os.ReadFile(filepath.Join(dirs[0], "result.json"))
	require.NoError(t, err)
	require.Equal(t, []byte(reply), persisted, "the retry must use the immutable accepted result bytes")
	db, err = sql.Open("sqlite", f.db)
	require.NoError(t, err)
	_, err = db.Exec(`DROP TRIGGER fail_e42_gate_summary`)
	require.NoError(t, err)
	require.NoError(t, db.Close())

	// Apply the same immutable result and operation identity after the transient
	// store failure. The result file must be byte-identical to the sidecar.
	applied := f.applyResult(t, session, runID, reply)
	require.NotNil(t, applied.ReworkStop)
	require.False(t, applied.ReworkStop.ShouldPause, "the retried semantic result strictly shrinks the earlier blocker set")
	require.Equal(t, []string{"blocker-a", "blocker-b", "blocker-c"}, applied.ReworkStop.PriorBlockers)
	require.Equal(t, []string{"blocker-a", "blocker-b"}, applied.ReworkStop.CurrentBlockers)
	window := f.readReworkWindow(t)
	require.Len(t, window, 2, "infrastructure retry preserves the earlier entry and adds one semantic result")
	require.Equal(t, before[0].Blockers, window[0].Blockers)
	require.Equal(t, map[string]struct{}{"blocker-a": {}, "blocker-b": {}}, window[1].Blockers)
	require.True(t, runner.ReworkHistoryMadeProgress(tc009BlockerSets(window)))
	f.shark(t, "release", f.key, "--session", session)
}

func (f reworkStopFixture) readReworkWindow(t *testing.T) []runner.GateReworkEntry {
	t.Helper()
	notes := reworkStopCLINotes{fixture: f}
	reader := runner.GateResultHistoryReader{Notes: notes}
	window, err := reader.ReadGateReworkWindow(context.Background(), f.project, models.EntityTypeBug, f.key, "review")
	require.NoError(t, err)
	return window
}

type reworkStopCLINotes struct{ fixture reworkStopFixture }

func (r reworkStopCLINotes) ListNotes(_ context.Context, entityType models.EntityType, entityKey string, _ []string) ([]*models.EntityNote, error) {
	cmd := exec.Command(r.fixture.binary, string(entityType), "notes", entityKey, "--db", r.fixture.db, "--json")
	cmd.Dir = r.fixture.project
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("read fixture notes: %w", err)
	}
	var notes []*models.EntityNote
	if err := json.Unmarshal(data, &notes); err != nil {
		return nil, err
	}
	return notes, nil
}

// assertTC006UnknownEvidence checks that every caller pauses on unknown
// evidence and that the diagnostic is bounded and names no local path.
func assertTC006UnknownEvidence(t *testing.T, f reworkStopFixture, status string) {
	t.Helper()
	assertTC006PausedEverywhere(t, f, status, "unknown_evidence")
	resp := f.next(t)
	require.NotEmpty(t, resp.ReworkStop.Diagnostic)
	require.LessOrEqual(t, len(resp.ReworkStop.Diagnostic), 160)
	require.NotContains(t, resp.ReworkStop.Diagnostic, f.project, "the diagnostic names no local path")
}
