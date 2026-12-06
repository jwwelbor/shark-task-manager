package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gatepersist"
	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workercontrol"
	"github.com/stretchr/testify/require"
)

func TestTC006_AdmissionNarrowRoutesAndUnverifiedCandidates(t *testing.T) {
	for _, mode := range []string{"malformed", "missing", "ambiguous", "unavailable", "task", "bug-development", "custom-development"} {
		t.Run(mode, func(t *testing.T) { runTC006Edge(t, mode) })
	}
}

func runTC006Edge(t *testing.T, mode string) {
	t.Helper()
	root, baseline := newFilePrecheckRepo(t)
	marker := filepath.Join(t.TempDir(), "must-not-execute")
	refs := []workercontrol.EvidenceRef{{Kind: "bug_review_baseline", Pointer: baseline}}
	switch mode {
	case "malformed":
		refs[0].Pointer = "$(shell touch " + marker + ")"
	case "missing":
		refs = nil
	case "ambiguous":
		refs = append(refs, refs[0])
	}
	env := successfulDevelopmentEnvelope(baseline)
	if mode == "custom-development" {
		env.RecommendedOutcome = "ship"
	}
	env.Evidence = refs
	data, err := json.Marshal(env)
	require.NoError(t, err)
	notes := &fakeNoteWriter{}
	transition := &fakeTransitioner{status: map[string]string{"B001": "development"}}
	coord := gatepersist.NewCoordinator(notes, fakeNoteReader{}, fakeHistoryReader{}, fakeStatusValidator{valid: map[string]bool{"development": true, "code_review": true}}, transition, transition, &fakeLeaseReleaser{}, transition)
	req := GateIngestRequest{EnvelopeBytes: data, Coordinator: coord, ProjectRoot: root, WorkingDir: root, RunID: "tc006-" + mode, EntityKey: "B001", EntityType: models.EntityTypeBug, SourceStatus: "development", Gate: "development", Session: gatepersist.Session{ID: "test"}, OutcomeRoles: map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess, "fail": gateresult.RoleRouteRework}, Outcomes: map[string]string{"pass": "code_review", "fail": "development"}}
	tc006ConfigureEdge(&req, mode, root)
	result, err := IngestGateResult(context.Background(), req)
	require.NoError(t, err)
	skip := tc006SkipsCheck(mode)
	if skip {
		expected := "pass"
		if mode == "custom-development" {
			expected = "ship"
		}
		require.Equal(t, expected, result.OutcomeKey)
	} else {
		require.Equal(t, "fail", result.OutcomeKey)
	}
	require.Equal(t, req.Outcomes[result.OutcomeKey], result.ToStatus)
	metadata := ""
	for _, note := range notes.notes {
		metadata += note.metadata
	}
	if skip {
		require.NotContains(t, metadata, "deterministic_check")
	} else {
		require.Contains(t, metadata, "go-file-length-500")
		require.Contains(t, metadata, "outcome=fail")
		require.Contains(t, metadata, "candidate_tree=")
	}
	_, statErr := os.Stat(marker)
	require.True(t, os.IsNotExist(statErr))
}

func tc006ConfigureEdge(req *GateIngestRequest, mode, root string) {
	if mode == "task" {
		req.EntityType = models.EntityTypeTask
	}
	if mode == "bug-development" || mode == "custom-development" {
		if mode == "custom-development" {
			req.OutcomeRoles["ship"] = gateresult.RoleSuccess
			delete(req.OutcomeRoles, "pass")
			delete(req.Outcomes, "pass")
			req.Outcomes["ship"] = "development"
		} else {
			req.Outcomes["pass"] = "development"
		}
		req.Outcomes["fail"] = "code_review"
	}
	if mode == "unavailable" {
		req.WorkingDir = filepath.Join(root, "absent")
	}
}

func TestTC006_ForbiddenMarkerFilenamePersists(t *testing.T) {
	root, baseline := newFilePrecheckRepo(t)
	writePrecheckFile(t, root, "APİ_KEY.go", strings.Repeat("package p\n", 501))
	env := successfulDevelopmentEnvelope(baseline)
	data, err := json.Marshal(env)
	require.NoError(t, err)
	notes := &fakeNoteWriter{}
	transition := &fakeTransitioner{status: map[string]string{"B001": "development"}}
	coord := gatepersist.NewCoordinator(notes, fakeNoteReader{}, fakeHistoryReader{}, fakeStatusValidator{valid: map[string]bool{"development": true, "code_review": true}}, transition, transition, &fakeLeaseReleaser{}, transition)
	req := GateIngestRequest{EnvelopeBytes: data, Coordinator: coord, ProjectRoot: root, WorkingDir: root, RunID: "tc006-marker", EntityKey: "B001", EntityType: models.EntityTypeBug, SourceStatus: "development", Gate: "development", Session: gatepersist.Session{ID: "test"}, OutcomeRoles: map[string]gateresult.OutcomeRole{"pass": gateresult.RoleSuccess, "fail": gateresult.RoleRouteRework}, Outcomes: map[string]string{"pass": "code_review", "fail": "development"}}
	result, err := IngestGateResult(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, "fail", result.OutcomeKey)
	combined := ""
	for _, note := range notes.notes {
		combined += note.metadata
	}
	require.Contains(t, combined, "changed_path_hex=4150c4b05f4b45592e676f")
	require.NotContains(t, strings.ToLower(combined), "api_key")
}

func tc006SkipsCheck(mode string) bool {
	switch mode {
	case "task", "bug-development", "custom-development":
		return true
	}
	return false
}
