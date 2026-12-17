package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	cfgworkflow "github.com/jwwelbor/shark-task-manager/internal/config/workflow"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/research"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestB103_A9_RejectionZeroValue(t *testing.T) {
	var nilError *TransitionRejectedError
	assert.Equal(t, "transition rejected", nilError.Error())
	assert.Nil(t, nilError.Unwrap())
	zero := &TransitionRejectedError{}
	assert.Equal(t, "transition rejected", zero.Error())
	assert.Nil(t, zero.Unwrap())
	original := errors.New("private detail")
	normal := &TransitionRejectedError{Err: original}
	require.ErrorIs(t, normal, original)
	assert.Equal(t, original.Error(), normal.Error())
}

func TestB103_A10_InvalidStatusNeverSentToClient(t *testing.T) {
	const secret = "PRIVATE-B103-STATUS"
	rig := newPreservationRig(secret)
	_, err := rig.move(preservationMove{level: "task", target: "development"})
	marked := requireRejected(t, err)
	assert.Equal(t, invalidTransitionMessage, marked.ClientMessage)
	assert.NotContains(t, marked.ClientMessage, secret)
	assert.Contains(t, err.Error(), secret)
	rig.requireNoWrite(t)
}

func TestB103_A8_ResearchPathsKeepDiagnosticsPrivate(t *testing.T) {
	for _, level := range []string{"epic", "feature"} {
		t.Run(level+"/outside", func(t *testing.T) {
			for _, absolute := range []bool{false, true} {
				t.Run(fmt.Sprintf("absolute=%t", absolute), func(t *testing.T) {
					base := t.TempDir()
					root := filepath.Join(base, "project")
					require.NoError(t, os.Mkdir(root, 0700))
					outside := filepath.Join(base, "PRIVATE-B103-OUTSIDE")
					require.NoError(t, os.Mkdir(outside, 0700))
					rig := newResearchRig(researchPasses()[level])
					path := filepath.Join("..", filepath.Base(outside), "entity.md")
					if absolute {
						path = string(filepath.Separator) + path
					}
					rig.file = &path
					err := rig.pass(context.Background(), root, researchPasses()[level])
					rejected := requireRejected(t, err)
					assert.Equal(t, researchMessage, rejected.ClientMessage)
					assert.NotContains(t, rejected.ClientMessage, "PRIVATE-B103")
					assert.Contains(t, err.Error(), "PRIVATE-B103-OUTSIDE")
					rig.requireNoWrite(t)
				})
			}
		})
		t.Run(level+"/malformed_inside", func(t *testing.T) {
			root := t.TempDir()
			rig := newResearchRig(researchPasses()[level])
			path := filepath.Join("docs", "plan", "entity.md")
			rig.file = &path
			actual, err := research.ArtifactPaths(root, mustResearchEntity(t, rig))
			require.NoError(t, err)
			require.NoError(t, os.MkdirAll(filepath.Dir(actual.Report), 0700))
			require.NoError(t, os.WriteFile(actual.Report, []byte("---\nresearch_schema: 2\nrigor: PRIVATE-B103-REASON\ncategories: [backend]\nrelated_work: false\n---\n"), 0600))
			err = rig.pass(context.Background(), root, researchPasses()[level])
			rejected := requireRejected(t, err)
			assert.Equal(t, researchMessage, rejected.ClientMessage)
			assert.NotContains(t, rejected.ClientMessage, "PRIVATE-B103")
			assert.Contains(t, err.Error(), "PRIVATE-B103-REASON")
			rig.requireNoWrite(t)
		})
	}
}

func mustResearchEntity(t *testing.T, rig *researchRig) models.Entity {
	t.Helper()
	e, err := rig.GetByKey(context.Background(), "KEY")
	require.NoError(t, err)
	return e
}

func TestB103_A10_HistoryMarkersNeverSentToClient(t *testing.T) {
	for _, tc := range []struct{ name, from, to, marker string }{
		{"invalid_from", "PRIVATE-B103-FROM", "blocked", "PRIVATE-B103-FROM"},
		{"invalid_to", "research", "PRIVATE-B103-TO", "PRIVATE-B103-TO"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newParkedFixture(shippedRoot(), workflow.LevelBug, "research", "blocked")
			f.reader.past = []*models.EntityHistory{resumeRow(1, tc.from, tc.to)}
			err := f.exit("development", TransitionOptions{})
			marked := requireRejected(t, err)
			require.ErrorIs(t, err, ErrParkingResumeUnresolved)
			assert.Contains(t, err.Error(), tc.marker)
			assert.Equal(t, parkingResumeMessage, marked.ClientMessage)
			assert.NotContains(t, marked.ClientMessage, tc.marker)
			f.rig.requireNoWrite(t)
		})
	}
}

func TestB103_A10_ParkingTargetIsPrivate(t *testing.T) {
	const marker = "PRIVATE-B103-TARGET"
	yaml := `version: "1.0"
start: research
steps:
  research: {phase: research, outcomes: {pass: done, blocked: blocked}}
  blocked: {phase: blocked, parking: true, action: pause, outcomes: {pass: PRIVATE-B103-TARGET, fail: research}}
  PRIVATE-B103-TARGET: {phase: planning, outcomes: {pass: done}}
  done: {phase: done, terminal: true}
`
	wf, err := cfgworkflow.ParseWorkflowYAMLBytes([]byte(yaml), "test:b103.yaml")
	require.NoError(t, err)
	root := workflow.NewServiceFromMultiLevel(&config.MultiLevelWorkflow{Bug: wf})
	fixture := newParkedFixture(root, workflow.LevelBug, "research", "blocked")
	err = fixture.exit(marker, TransitionOptions{})
	marked := requireRejected(t, err)
	require.ErrorIs(t, err, ErrParkingExitNotAllowed)
	assert.Equal(t, parkingExitMessage, marked.ClientMessage)
	assert.Contains(t, err.Error(), marker)
	assert.NotContains(t, marked.ClientMessage, marker)
	fixture.rig.requireNoWrite(t)
}

func TestB103_A8_ResearchParseErrorRetainsType(t *testing.T) {
	root := t.TempDir()
	writeProjectFile(t, root, researchReportPath, "---\nresearch_schema: [PRIVATE-B103]\n---\n")
	rig := newResearchRig(researchPasses()["feature"])
	err := rig.pass(context.Background(), root, researchPasses()["feature"])
	marked := requireRejected(t, err)
	var typed *yaml.TypeError
	require.ErrorAs(t, err, &typed)
	assert.Equal(t, researchMessage, marked.ClientMessage)
	assert.NotContains(t, marked.ClientMessage, "PRIVATE-B103")
	rig.requireNoWrite(t)
}
