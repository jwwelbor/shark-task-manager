package commands

import (
	"context"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

func TestParseReorderTarget(t *testing.T) {
	three := 3
	for _, tc := range []struct {
		name    string
		args    []string
		flags   []string
		want    services.ReorderTarget
		wantErr string
	}{
		{name: "position", args: []string{"3"}, want: services.ReorderTarget{Position: &three}},
		{name: "top", flags: []string{"top"}, want: services.ReorderTarget{Top: true}},
		{name: "bottom", flags: []string{"bottom"}, want: services.ReorderTarget{Bottom: true}},
		{name: "position and bottom", args: []string{"3"}, flags: []string{"bottom"}, wantErr: "mutually exclusive"},
		{name: "top and bottom", flags: []string{"top", "bottom"}, wantErr: "mutually exclusive"},
		{name: "missing", wantErr: "specify a position"},
		{name: "not a number", args: []string{"x"}, wantErr: "positive integer"},
		{name: "trailing characters", args: []string{"3abc"}, wantErr: "positive integer"},
		{name: "zero", args: []string{"0"}, wantErr: "positive integer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := &cobra.Command{}
			cmd.Flags().Bool("top", false, "")
			cmd.Flags().Bool("bottom", false, "")
			for _, f := range tc.flags {
				require.NoError(t, cmd.Flags().Set(f, "true"))
			}

			got, err := parseReorderTarget(cmd, append([]string{"S001", "B001"}, tc.args...))

			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// Each bulk flag selects a different entity type; a mis-mapping would assign
// the wrong items to a sprint.
func TestParseSprintBulkAdd(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags map[string]string
		want  services.BulkAddInput
	}{
		{name: "none"},
		{name: "bugs", flags: map[string]string{"bulk-bugs": "true"}, want: services.BulkAddInput{EntityTypes: []string{"bug"}}},
		{name: "tech debt", flags: map[string]string{"bulk-tech-debt": "true"}, want: services.BulkAddInput{EntityTypes: []string{"tech_debt"}}},
		{name: "changes", flags: map[string]string{"bulk-changes": "true"}, want: services.BulkAddInput{EntityTypes: []string{"change_card"}}},
		{
			name:  "all types",
			flags: map[string]string{"bulk-bugs": "true", "bulk-tech-debt": "true", "bulk-changes": "true"},
			want:  services.BulkAddInput{EntityTypes: []string{"bug", "tech_debt", "change_card"}},
		},
		{
			name:  "feature takes precedence",
			flags: map[string]string{"bulk": "E07-F01", "bulk-bugs": "true"},
			want:  services.BulkAddInput{FeatureKey: "E07-F01"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := &cobra.Command{}
			cmd.Flags().String("bulk", "", "")
			for _, f := range []string{"bulk-bugs", "bulk-tech-debt", "bulk-changes"} {
				cmd.Flags().Bool(f, false, "")
			}
			for name, value := range tc.flags {
				require.NoError(t, cmd.Flags().Set(name, value))
			}

			assert.Equal(t, tc.want, parseSprintBulkAdd(cmd))
		})
	}
}

// A bulk run must carry the sprint and the operator's override reason through
// to the service, or blocked work cannot be admitted in bulk.
func TestRunSprintAdd_BulkForwardsSprintAndOverrideReason(t *testing.T) {
	var got services.BulkAddInput
	originalSvc := sprintAssignmentSvcOverride
	t.Cleanup(func() { sprintAssignmentSvcOverride = originalSvc })
	sprintAssignmentSvcOverride = &MockSprintService{
		BulkAddToSprintFunc: func(_ context.Context, input services.BulkAddInput) (*services.BulkAddResult, error) {
			got = input
			return &services.BulkAddResult{}, nil
		},
	}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	cmd.Flags().String("bulk", "", "")
	cmd.Flags().Bool("bulk-bugs", false, "")
	cmd.Flags().String("override-reason", "", "")
	cmd.Flags().Int("at", 0, "")
	require.NoError(t, cmd.Flags().Set("bulk-bugs", "true"))
	require.NoError(t, cmd.Flags().Set("override-reason", "prerequisite lands this sprint"))

	_, err := captureStdoutForTest(t, func() error { return runSprintAdd(cmd, []string{"S001"}) })

	require.NoError(t, err)
	assert.Equal(t, services.BulkAddInput{
		SprintKey:      "S001",
		EntityTypes:    []string{"bug"},
		OverrideReason: "prerequisite lands this sprint",
	}, got)
}

// Agents parse `sprint next --json`; an empty queue must be the literal null.
func TestRunSprintNext_JSONEmptyQueuePrintsNull(t *testing.T) {
	originalJSON := cli.GlobalConfig.JSON
	originalSvc := sprintAssignmentSvcOverride
	t.Cleanup(func() {
		cli.GlobalConfig.JSON = originalJSON
		sprintAssignmentSvcOverride = originalSvc
	})
	cli.GlobalConfig.JSON = true
	sprintAssignmentSvcOverride = &MockSprintService{
		GetNextTaskFunc: func(context.Context, string) (*services.BacklogItemView, error) {
			return nil, nil
		},
	}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	cmd.Flags().String("agent", "", "")

	out, err := captureStdoutForTest(t, func() error { return runSprintNext(cmd, nil) })

	require.NoError(t, err)
	assert.Equal(t, "null", strings.TrimSpace(out))
}
