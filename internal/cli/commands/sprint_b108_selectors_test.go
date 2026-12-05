package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jwwelbor/shark-task-manager/internal/cli"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

type b108AssignmentSpy struct {
	single    []services.AddEntityInput
	bulk      []services.BulkAddInput
	singleErr error
}

func (s *b108AssignmentSpy) service() *MockSprintService {
	return &MockSprintService{
		AddEntityToSprintFunc: func(_ context.Context, input services.AddEntityInput) (*models.SprintAssignment, *services.CapacityWarning, error) {
			s.single = append(s.single, input)
			return &models.SprintAssignment{}, nil, s.singleErr
		},
		BulkAddToSprintFunc: func(_ context.Context, input services.BulkAddInput) (*services.BulkAddResult, error) {
			s.bulk = append(s.bulk, input)
			return b108BulkFixture(), nil
		},
	}
}

func b108BulkFixture() *services.BulkAddResult {
	return &services.BulkAddResult{
		AddedByType:      map[string]int{"task": 2, "bug": 3},
		SkippedByType:    map[string]int{"task": 1},
		CapacityWarnings: []*services.CapacityWarning{{AgentType: "backend", Capacity: 30, Allocated: 35}},
	}
}

func assertB108BulkJSON(t *testing.T, out string) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewBufferString(out))
	var got map[string]interface{}
	require.NoError(t, dec.Decode(&got))
	require.Equal(t, io.EOF, dec.Decode(&struct{}{}))
	require.Equal(t, map[string]interface{}{
		"AddedByType":      map[string]interface{}{"task": float64(2), "bug": float64(3)},
		"SkippedByType":    map[string]interface{}{"task": float64(1)},
		"CapacityWarnings": []interface{}{map[string]interface{}{"AgentType": "backend", "Capacity": float64(30), "Allocated": float64(35)}},
	}, got)
}

type b108BulkSelector struct {
	flag, value string
	featureKey  string
	entityTypes []string
}

var b108BulkSelectors = []b108BulkSelector{
	{flag: "bulk", value: "E07-F01", featureKey: "E07-F01"},
	{flag: "bulk-bugs", value: "true", entityTypes: []string{"bug"}},
	{flag: "bulk-tech-debt", value: "true", entityTypes: []string{"tech_debt"}},
	{flag: "bulk-changes", value: "true", entityTypes: []string{"change_card"}},
}

func TestB108_BulkSelectorsPreserveExactInputsAndPriority(t *testing.T) {
	old := *cli.GlobalConfig
	defer func() { *cli.GlobalConfig = old }()
	cli.GlobalConfig.JSON, cli.GlobalConfig.Field = true, ""
	for _, selector := range b108BulkSelectors {
		t.Run(selector.flag, func(t *testing.T) {
			observeB108BulkSelector(t, selector)
		})
	}
}

func observeB108BulkSelector(t *testing.T, selector b108BulkSelector) {
	t.Helper()
	spy := &b108AssignmentSpy{}
	defer setupSprintTest(t, spy.service())()
	cmd := b108Command()
	require.NoError(t, cmd.Flags().Set(selector.flag, selector.value))
	require.NoError(t, cmd.Flags().Set("override-reason", b108OverrideReason))
	args := []string{"S024"}
	switch selector.flag {
	case "bulk":
		require.NoError(t, cmd.Flags().Set("entity", "B001"))
	case "bulk-bugs":
		args = append(args, "E07-F01-001")
	}
	out, errOut, err := b108Capture(t, cmd, args)
	require.NoError(t, err)
	require.Empty(t, errOut)
	require.Empty(t, spy.single)
	require.Equal(t, []services.BulkAddInput{{
		SprintKey: "S024", FeatureKey: selector.featureKey, EntityTypes: selector.entityTypes, OverrideReason: b108OverrideReason,
	}}, spy.bulk)
	assertB108ValidOverrideFixture(t, spy.bulk[0].OverrideReason)
	assertB108BulkJSON(t, out)
}

func assertB108ValidOverrideFixture(t *testing.T, reason string) {
	t.Helper()
	require.GreaterOrEqual(t, utf8.RuneCountInString(strings.TrimSpace(reason)), 20)
	require.LessOrEqual(t, utf8.RuneCountInString(strings.TrimSpace(reason)), 500)
}

func TestB108_ConflictingOrMissingSelectorsDoNotDispatch(t *testing.T) {
	const positionError = "--at cannot be combined with bulk flags (--bulk, --bulk-bugs, --bulk-tech-debt, --bulk-changes)"
	for _, selector := range b108BulkSelectors {
		t.Run(selector.flag, func(t *testing.T) {
			cmd := b108Command()
			require.NoError(t, cmd.Flags().Set(selector.flag, selector.value))
			require.NoError(t, cmd.Flags().Set("at", "2"))
			assertB108SelectorError(t, cmd, positionError)
		})
	}
	t.Run("missing entity", func(t *testing.T) {
		const missingError = "provide an entity key (positional arg or --entity=<key>), or use --bulk/--bulk-bugs/--bulk-tech-debt/--bulk-changes for bulk add"
		assertB108SelectorError(t, b108Command(), missingError)
	})
}

func assertB108SelectorError(t *testing.T, cmd *cobra.Command, want string) {
	t.Helper()
	spy := &b108AssignmentSpy{}
	defer setupSprintTest(t, spy.service())()
	out, errOut, err := b108Capture(t, cmd, []string{"S024"})
	require.EqualError(t, err, want)
	require.Empty(t, out)
	require.Empty(t, errOut)
	require.Empty(t, spy.single)
	require.Empty(t, spy.bulk)
}

func TestB108_ExplicitInvalidPositionsReachService(t *testing.T) {
	for _, position := range []int{0, -1} {
		t.Run(strconv.Itoa(position), func(t *testing.T) {
			want := fmt.Sprintf("invalid position %d for sprint S024: position must be >= 1", position)
			spy := &b108AssignmentSpy{singleErr: errors.New(want)}
			defer setupSprintTest(t, spy.service())()
			cmd := b108Command()
			require.NoError(t, cmd.Flags().Set("at", strconv.Itoa(position)))
			stdout, stderr, err := b108Capture(t, cmd, []string{"S024", "E07-F01-001"})
			require.ErrorIs(t, err, spy.singleErr)
			require.EqualError(t, err, want)
			require.Equal(t, []services.AddEntityInput{{SprintKey: "S024", EntityKey: "E07-F01-001", Position: &position}}, spy.single)
			require.Empty(t, spy.bulk)
			require.Empty(t, stdout)
			require.Empty(t, stderr)
		})
	}
}

func TestB108_EntityFlagWinsOverPositional(t *testing.T) {
	old := *cli.GlobalConfig
	defer func() { *cli.GlobalConfig = old }()
	cli.GlobalConfig.JSON, cli.GlobalConfig.NoColor = false, true
	spy := &b108AssignmentSpy{}
	defer setupSprintTest(t, spy.service())()
	cmd := b108Command()
	require.NoError(t, cmd.Flags().Set("entity", "E07-F01-002"))
	out, errOut, err := b108Capture(t, cmd, []string{"S024", "E07-F01-001"})
	require.NoError(t, err)
	require.Empty(t, errOut)
	require.Empty(t, spy.bulk)
	require.Equal(t, []services.AddEntityInput{{SprintKey: "S024", EntityKey: "E07-F01-002"}}, spy.single)
	require.Equal(t, "✓ Added E07-F01-002 to sprint S024\n", out)
}
