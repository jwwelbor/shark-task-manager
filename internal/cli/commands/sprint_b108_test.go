package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/testcapture"
	"github.com/pterm/pterm"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"
)

const b108OverrideReason = "Required integration work is ready for controlled admission"

func b108Command() *cobra.Command {
	cmd := &cobra.Command{}
	cmd.Flags().String("entity", "", "")
	cmd.Flags().String("bulk", "", "")
	cmd.Flags().Bool("bulk-bugs", false, "")
	cmd.Flags().Bool("bulk-tech-debt", false, "")
	cmd.Flags().Bool("bulk-changes", false, "")
	cmd.Flags().String("override-reason", "", "")
	cmd.Flags().Int("at", 0, "")
	return cmd
}

func b108Capture(t *testing.T, cmd *cobra.Command, args []string) (string, string, error) {
	t.Helper()
	return b108CaptureRun(t, func() error { return runSprintAdd(cmd, args) })
}

func b108CaptureRun(t *testing.T, run func() error) (string, string, error) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	outR, outW, err := testcapture.NewDrainingPipe()
	require.NoError(t, err)
	defer func() { _ = outW.Close(); _ = outR.Close() }()
	errR, errW, err := testcapture.NewDrainingPipe()
	require.NoError(t, err)
	defer func() { _ = errW.Close(); _ = errR.Close() }()
	os.Stdout, os.Stderr = outW, errW
	oldWarning, oldSuccess, oldInfo := pterm.Warning.Writer, pterm.Success.Writer, pterm.Info.Writer
	pterm.Warning.Writer, pterm.Success.Writer, pterm.Info.Writer = outW, outW, outW
	defer func() {
		os.Stdout, os.Stderr = oldOut, oldErr
		pterm.Warning.Writer, pterm.Success.Writer, pterm.Info.Writer = oldWarning, oldSuccess, oldInfo
	}()
	runErr := run()
	require.NoError(t, outW.Close())
	require.NoError(t, errW.Close())
	out, err := io.ReadAll(outR)
	require.NoError(t, err)
	stderr, err := io.ReadAll(errR)
	require.NoError(t, err)
	return string(out), string(stderr), runErr
}

func TestB108_CapturePreservesCommandErrorWriter(t *testing.T) {
	root := cli.RootCmd
	require.Same(t, os.Stderr, root.ErrOrStderr(), "root must start with the default stderr")
	_, _, err := b108CaptureRun(t, func() error { return nil })
	require.NoError(t, err)
	previous := os.Stderr
	reader, replacement, err := testcapture.NewDrainingPipe()
	require.NoError(t, err)
	os.Stderr = replacement
	defer func() { os.Stderr = previous; replacement.Close(); reader.Close() }()
	require.Same(t, replacement, root.ErrOrStderr(), "root must continue to resolve stderr dynamically")

	cmd := &cobra.Command{}
	var explicit bytes.Buffer
	cmd.SetErr(&explicit)
	_, _, err = b108CaptureRun(t, func() error { return nil })
	require.NoError(t, err)
	require.Same(t, &explicit, cmd.ErrOrStderr(), "explicit stderr writer must remain unchanged")
}

func TestB108_CaptureClosesWritersOnPanic(t *testing.T) {
	oldOut, oldErr := os.Stdout, os.Stderr
	oldWarning, oldSuccess, oldInfo := pterm.Warning.Writer, pterm.Success.Writer, pterm.Info.Writer
	var capturedOut, capturedErr *os.File
	require.PanicsWithValue(t, "abort capture", func() {
		_, _, _ = b108CaptureRun(t, func() error {
			capturedOut, capturedErr = os.Stdout, os.Stderr
			panic("abort capture")
		})
	})
	require.Same(t, oldOut, os.Stdout)
	require.Same(t, oldErr, os.Stderr)
	require.Equal(t, oldWarning, pterm.Warning.Writer)
	require.Equal(t, oldSuccess, pterm.Success.Writer)
	require.Equal(t, oldInfo, pterm.Info.Writer)
	_, err := capturedOut.WriteString("closed")
	require.ErrorIs(t, err, os.ErrClosed)
	_, err = capturedErr.WriteString("closed")
	require.ErrorIs(t, err, os.ErrClosed)
}

type b108FailingWriter struct {
	attempted []byte
}

func (w *b108FailingWriter) Write(p []byte) (int, error) {
	w.attempted = append(w.attempted, p...)
	return 0, io.ErrClosedPipe
}

func TestB108_JSONSuccessWithBrokenAdvisoryWriter(t *testing.T) {
	old := *cli.GlobalConfig
	defer func() { *cli.GlobalConfig = old }()
	cli.GlobalConfig.JSON, cli.GlobalConfig.Field = true, ""
	mock := &MockSprintService{AddEntityToSprintFunc: func(context.Context, services.AddEntityInput) (*models.SprintAssignment, *services.CapacityWarning, error) {
		return &models.SprintAssignment{EntityID: 1001}, &services.CapacityWarning{AgentType: "backend", Capacity: 30, Allocated: 35}, nil
	}}
	defer setupSprintTest(t, mock)()
	cmd := b108Command()
	writer := &b108FailingWriter{}
	cmd.SetErr(writer)
	out, stderr, err := b108Capture(t, cmd, []string{"S024", "E07-F01-001"})
	require.NoError(t, err)
	require.Equal(t, "Capacity warning: backend is over capacity (35/30 pts allocated)\n", string(writer.attempted))
	require.Empty(t, stderr)
	var got map[string]interface{}
	dec := json.NewDecoder(bytes.NewBufferString(out))
	require.NoError(t, dec.Decode(&got))
	require.Equal(t, io.EOF, dec.Decode(&struct{}{}))
	require.Equal(t, float64(1001), got["entity_id"])
}

func TestB108_TC_J01_WarningJSONStreams(t *testing.T) {
	old := *cli.GlobalConfig
	defer func() { *cli.GlobalConfig = old }()
	order := 3
	fixture := &models.SprintAssignment{ID: 1, SprintID: 24, EntityType: "task", EntityID: 1001, AssignedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), SprintOrder: &order}
	warning := &services.CapacityWarning{AgentType: "backend", Capacity: 30, Allocated: 35}
	mock := &MockSprintService{AddEntityToSprintFunc: func(context.Context, services.AddEntityInput) (*models.SprintAssignment, *services.CapacityWarning, error) {
		return fixture, warning, nil
	}}
	defer setupSprintTest(t, mock)()
	for _, noColor := range []bool{false, true} {
		cli.GlobalConfig.JSON, cli.GlobalConfig.NoColor = true, noColor
		out, stderr, err := b108Capture(t, b108Command(), []string{"S024", "E07-F01-001"})
		require.NoError(t, err)
		dec := json.NewDecoder(bytes.NewBufferString(out))
		var value map[string]interface{}
		require.NoError(t, dec.Decode(&value), "stdout: %q", out)
		require.Equal(t, io.EOF, dec.Decode(&struct{}{}))
		require.Equal(t, "Capacity warning: backend is over capacity (35/30 pts allocated)\n", stderr)
	}
}

func TestB108_TC_U02_HumanWarningAndOrderedSuccess(t *testing.T) {
	old := *cli.GlobalConfig
	defer func() { *cli.GlobalConfig = old }()
	cli.GlobalConfig.JSON, cli.GlobalConfig.NoColor = false, true
	order := 3
	mock := &MockSprintService{AddEntityToSprintFunc: func(context.Context, services.AddEntityInput) (*models.SprintAssignment, *services.CapacityWarning, error) {
		return &models.SprintAssignment{SprintOrder: &order}, &services.CapacityWarning{AgentType: "backend", Capacity: 30, Allocated: 35}, nil
	}}
	defer setupSprintTest(t, mock)()
	out, stderr, err := b108Capture(t, b108Command(), []string{"S024", "E07-F01-001"})
	require.NoError(t, err)
	require.Equal(t, "⚠ Capacity warning: backend is over capacity (35/30 pts allocated)\n✓ Added E07-F01-001 to sprint S024 at position 3\n", out)
	require.Empty(t, stderr)
}

func TestB108_InputsAndOrderedJSON(t *testing.T) {
	old := *cli.GlobalConfig
	defer func() { *cli.GlobalConfig = old }()
	cli.GlobalConfig.JSON, cli.GlobalConfig.NoColor = true, true
	order := 3
	assigned := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	fixture := &models.SprintAssignment{ID: 1, SprintID: 24, EntityType: "task", EntityID: 1001, AssignedAt: assigned, SprintOrder: &order}
	var inputs []services.AddEntityInput
	mock := &MockSprintService{AddEntityToSprintFunc: func(_ context.Context, input services.AddEntityInput) (*models.SprintAssignment, *services.CapacityWarning, error) {
		inputs = append(inputs, input)
		return fixture, &services.CapacityWarning{AgentType: "backend", Capacity: 30, Allocated: 35}, nil
	}}
	defer setupSprintTest(t, mock)()
	cmd := b108Command()
	require.NoError(t, cmd.Flags().Set("entity", "E07-F01-001"))
	require.NoError(t, cmd.Flags().Set("at", "3"))
	require.NoError(t, cmd.Flags().Set("override-reason", b108OverrideReason))
	out, stderr, err := b108Capture(t, cmd, []string{"S024"})
	require.NoError(t, err)
	require.Equal(t, "Capacity warning: backend is over capacity (35/30 pts allocated)\n", stderr)
	require.Equal(t, []services.AddEntityInput{{SprintKey: "S024", EntityKey: "E07-F01-001", OverrideReason: b108OverrideReason, Position: &order}}, inputs)
	var got map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(out), &got))
	require.Equal(t, map[string]interface{}{"id": float64(1), "sprint_id": float64(24), "entity_type": "task", "entity_id": float64(1001), "assigned_at": "2026-01-01T00:00:00Z", "sprint_order": float64(3)}, got)
}

func TestB108_DefaultPositionAndOptionalFields(t *testing.T) {
	old := *cli.GlobalConfig
	defer func() { *cli.GlobalConfig = old }()
	cli.GlobalConfig.JSON = true
	order := 5
	assigned := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	fixture := &models.SprintAssignment{ID: 1, SprintID: 24, EntityType: "task", EntityID: 1001, AssignedAt: assigned, SprintOrder: &order}
	var inputs []services.AddEntityInput
	mock := &MockSprintService{AddEntityToSprintFunc: func(_ context.Context, input services.AddEntityInput) (*models.SprintAssignment, *services.CapacityWarning, error) {
		inputs = append(inputs, input)
		return fixture, nil, nil
	}}
	defer setupSprintTest(t, mock)()
	out, stderr, err := b108Capture(t, b108Command(), []string{"S024", "E07-F01-001"})
	require.NoError(t, err)
	require.Empty(t, stderr)
	require.Equal(t, []services.AddEntityInput{{SprintKey: "S024", EntityKey: "E07-F01-001"}}, inputs)
	var got map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(out), &got))
	require.Equal(t, float64(5), got["sprint_order"])
	fixture.SprintOrder, fixture.RemovedAt = nil, &assigned
	out, stderr, err = b108Capture(t, b108Command(), []string{"S024", "E07-F01-001"})
	require.NoError(t, err)
	require.Empty(t, stderr)
	// Unmarshal into a fresh map to verify omitted keys rather than retained values.
	got = nil
	require.NoError(t, json.Unmarshal([]byte(out), &got))
	require.NotContains(t, got, "sprint_order")
	require.Equal(t, "2026-01-01T00:00:00Z", got["removed_at"])
}

func TestB108_BulkJSONAndHuman(t *testing.T) {
	old := *cli.GlobalConfig
	defer func() { *cli.GlobalConfig = old }()
	cli.GlobalConfig.NoColor = true
	result := &services.BulkAddResult{AddedByType: map[string]int{"task": 2, "bug": 3}, SkippedByType: map[string]int{"task": 1}, CapacityWarnings: []*services.CapacityWarning{{AgentType: "backend", Capacity: 30, Allocated: 35}}}
	var inputs []services.BulkAddInput
	mock := &MockSprintService{BulkAddToSprintFunc: func(_ context.Context, input services.BulkAddInput) (*services.BulkAddResult, error) {
		inputs = append(inputs, input)
		return result, nil
	}}
	defer setupSprintTest(t, mock)()
	cmd := b108Command()
	require.NoError(t, cmd.Flags().Set("bulk", "E07-F01"))
	require.NoError(t, cmd.Flags().Set("override-reason", b108OverrideReason))
	cli.GlobalConfig.JSON = true
	out, stderr, err := b108Capture(t, cmd, []string{"S024"})
	require.NoError(t, err)
	require.Empty(t, stderr)
	require.Equal(t, []services.BulkAddInput{{SprintKey: "S024", FeatureKey: "E07-F01", OverrideReason: b108OverrideReason}}, inputs)
	dec := json.NewDecoder(bytes.NewBufferString(out))
	var got map[string]interface{}
	require.NoError(t, dec.Decode(&got))
	require.Equal(t, io.EOF, dec.Decode(&struct{}{}))
	require.Equal(t, map[string]interface{}{"AddedByType": map[string]interface{}{"task": float64(2), "bug": float64(3)}, "SkippedByType": map[string]interface{}{"task": float64(1)}, "CapacityWarnings": []interface{}{map[string]interface{}{"AgentType": "backend", "Capacity": float64(30), "Allocated": float64(35)}}}, got)
	cli.GlobalConfig.JSON = false
	out, stderr, err = b108Capture(t, cmd, []string{"S024"})
	require.NoError(t, err)
	require.Empty(t, stderr)
	require.Contains(t, out, "Bulk add complete: 5 added, 1 skipped\n")
	require.Contains(t, out, "task: 2 added\n")
	require.Contains(t, out, "bug: 3 added\n")
	require.Contains(t, out, "Capacity warning: backend over capacity (35/30 pts)\n")
}

func TestB108_ServiceErrorsLeaveStreamsEmpty(t *testing.T) {
	old := *cli.GlobalConfig
	defer func() { *cli.GlobalConfig = old }()
	cli.GlobalConfig.JSON = true
	expected := errors.New("service failure")
	mock := &MockSprintService{
		AddEntityToSprintFunc: func(context.Context, services.AddEntityInput) (*models.SprintAssignment, *services.CapacityWarning, error) {
			return nil, nil, expected
		},
		BulkAddToSprintFunc: func(context.Context, services.BulkAddInput) (*services.BulkAddResult, error) { return nil, expected },
	}
	defer setupSprintTest(t, mock)()
	for _, bulk := range []bool{false, true} {
		cmd := b108Command()
		if bulk {
			require.NoError(t, cmd.Flags().Set("bulk", "E07-F01"))
		}
		out, stderr, err := b108Capture(t, cmd, []string{"S024", "E07-F01-001"})
		require.ErrorIs(t, err, expected)
		require.Empty(t, out)
		require.Empty(t, stderr)
	}
}

func TestB108_FieldExtraction(t *testing.T) {
	old := *cli.GlobalConfig
	defer func() { *cli.GlobalConfig = old }()
	cli.GlobalConfig.JSON, cli.GlobalConfig.Field = true, "entity_id"
	mock := &MockSprintService{AddEntityToSprintFunc: func(context.Context, services.AddEntityInput) (*models.SprintAssignment, *services.CapacityWarning, error) {
		return &models.SprintAssignment{EntityID: 1001}, &services.CapacityWarning{AgentType: "backend", Capacity: 30, Allocated: 35}, nil
	}}
	defer setupSprintTest(t, mock)()
	out, stderr, err := b108Capture(t, b108Command(), []string{"S024", "E07-F01-001"})
	require.NoError(t, err)
	require.Equal(t, "1001\n", out)
	require.Equal(t, "Capacity warning: backend is over capacity (35/30 pts allocated)\n", stderr)
}

func b108RunRootChild(t *testing.T) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestB108_RootOutputModes$")
	cmd.Dir = t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(cmd.Dir, ".sharkconfig.json"), []byte("{}"), 0600))
	cmd.Env = append(os.Environ(), "B108_ROOT_CHILD=1", "SHARK_OTEL_ENABLED=false", "SHARK_LOG_FILE=", "SHARK_OUTPUT=")
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", output)
}

func TestB108_RootOutputModes(t *testing.T) {
	if os.Getenv("B108_ROOT_CHILD") != "1" {
		b108RunRootChild(t)
		return
	}
	old := *cli.GlobalConfig
	changed := map[*pflag.Flag]bool{}
	cli.RootCmd.PersistentFlags().VisitAll(func(flag *pflag.Flag) { changed[flag] = flag.Changed })
	defer func() {
		resetB036RootState(t)
		*cli.GlobalConfig = old
		for flag, wasChanged := range changed {
			flag.Changed = wasChanged
		}
	}()
	mock := &MockSprintService{AddEntityToSprintFunc: func(context.Context, services.AddEntityInput) (*models.SprintAssignment, *services.CapacityWarning, error) {
		return &models.SprintAssignment{EntityID: 1001}, &services.CapacityWarning{AgentType: "backend", Capacity: 30, Allocated: 35}, nil
	}}
	defer setupSprintTest(t, mock)()
	cases := []struct {
		name  string
		flag  []string
		env   string
		field bool
	}{
		{name: "json flag", flag: []string{"--json"}},
		{name: "environment", env: "json"},
		{name: "field", flag: []string{"--field", "entity_id"}, field: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetB036RootState(t)
			t.Setenv("SHARK_OUTPUT", tc.env)
			args := append([]string{"sprint", "add", "S024", "E07-F01-001"}, tc.flag...)
			cli.RootCmd.SetArgs(args)
			out, stderr, err := b108CaptureRun(t, cli.RootCmd.Execute)
			require.NoError(t, err)
			require.Equal(t, "Capacity warning: backend is over capacity (35/30 pts allocated)\n", stderr)
			if tc.field {
				require.Equal(t, "1001\n", out)
				return
			}
			var got map[string]interface{}
			dec := json.NewDecoder(bytes.NewBufferString(out))
			require.NoError(t, dec.Decode(&got))
			require.Equal(t, io.EOF, dec.Decode(&struct{}{}))
			require.Equal(t, float64(1001), got["entity_id"])
		})
	}
}
