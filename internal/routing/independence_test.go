package routing_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/modelclass"
	"github.com/jwwelbor/shark-task-manager/internal/routing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTC09_Resolve_ModelFamilyIndependenceAndOrdering(t *testing.T) {
	cfg, err := routing.ParseConfig(map[string]interface{}{
		"classes": map[string]interface{}{
			"balanced": []interface{}{"claude:opus", "agy:claude-opus-9-9", "codex:fixture-sol"},
		},
	})
	require.NoError(t, err)

	author := routing.Author{
		EntityType:     "task",
		EntityKey:      "T-E07-F46-001",
		Step:           "development",
		Launcher:       "claude",
		RequestedModel: "fixture-opus",
		ReportedModel:  "claude-opus-4-5-20250929",
	}

	dec, err := routing.Resolve(routing.Input{
		EntityType:    "feature",
		Step:          "approval",
		StepClass:     modelclass.Balanced,
		IndependentOf: []string{"task.development"},
		Authors:       []routing.Author{author},
		Config:        cfg,
		Usable:        func(routing.Route, string) error { return nil },
	})
	require.NoError(t, err)
	assert.Equal(t, "codex:fixture-sol", dec.Chosen.String())
	assert.Equal(t, routing.IndependenceVerified, dec.Independence)
	assert.Nil(t, dec.Block)
	require.Len(t, dec.Skipped, 2)
	assert.Equal(t, routing.SkipReasonSameFamily, dec.Skipped[0].Reason)
	assert.Equal(t, "claude:opus", dec.Skipped[0].Route.String())
	assert.Equal(t, routing.SkipReasonSameFamily, dec.Skipped[1].Reason)
	assert.Equal(t, "agy:claude-opus-9-9", dec.Skipped[1].Route.String())
}

func TestTC09_Resolve_IndependenceBeforeAvailabilityAndCrossTier(t *testing.T) {
	t.Run("independence runs before availability", func(t *testing.T) {
		cfg, err := routing.ParseConfig(map[string]interface{}{
			"classes": map[string]interface{}{
				"balanced": []interface{}{"claude:opus", "codex:fixture-sol"},
			},
		})
		require.NoError(t, err)

		dec, err := routing.Resolve(routing.Input{
			EntityType:    "feature",
			Step:          "approval",
			StepClass:     modelclass.Balanced,
			IndependentOf: []string{"task.development"},
			Authors:       []routing.Author{{RequestedModel: "opus"}},
			Config:        cfg,
			Usable: func(r routing.Route, _ string) error {
				if r.Launcher == routing.LauncherCodex {
					return errors.New("codex not found")
				}
				return nil
			},
		})
		require.NoError(t, err)
		assert.True(t, dec.AllUnavailable, "must not fall back to colliding claude:opus")
		assert.Equal(t, "codex:fixture-sol", dec.Chosen.String())
		require.Len(t, dec.Skipped, 2)
		assert.Equal(t, routing.SkipReasonSameFamily, dec.Skipped[0].Reason)
		assert.Equal(t, routing.SkipReasonMissingCLI, dec.Skipped[1].Reason)
	})

	t.Run("different claude tier does not collide", func(t *testing.T) {
		dec, err := routing.Resolve(routing.Input{
			EntityType:    "feature",
			Step:          "approval",
			StepClass:     modelclass.Deep,
			IndependentOf: []string{"task.development"},
			Authors:       []routing.Author{{RequestedModel: "sonnet"}},
		})
		require.NoError(t, err)
		assert.Equal(t, "claude:opus", dec.Chosen.String())
		assert.Equal(t, routing.IndependenceVerified, dec.Independence)
		assert.Empty(t, dec.Skipped)
	})
}

func TestTC17_Resolve_UnknownOrMissingAuthorModel(t *testing.T) {
	t.Run("zero authors yields unverified_unknown_model", func(t *testing.T) {
		dec, err := routing.Resolve(routing.Input{
			EntityType: "feature", Step: "approval", StepClass: modelclass.Balanced,
			IndependentOf: []string{"task.development"}, Authors: nil,
		})
		require.NoError(t, err)
		assert.Equal(t, "claude:sonnet", dec.Chosen.String())
		assert.Equal(t, routing.IndependenceUnverifiedUnknown, dec.Independence)
		assert.Contains(t, dec.Notice, "independence unverified")
	})

	t.Run("empty author model yields unverified_unknown_model", func(t *testing.T) {
		dec, err := routing.Resolve(routing.Input{
			EntityType: "feature", Step: "approval", StepClass: modelclass.Balanced,
			IndependentOf: []string{"task.development"},
			Authors:       []routing.Author{{Launcher: "claude"}},
		})
		require.NoError(t, err)
		assert.Equal(t, routing.IndependenceUnverifiedUnknown, dec.Independence)
		assert.Contains(t, dec.Notice, "independence unverified")
	})
}

func TestTC17_Resolve_MixedAuthorsAndUnknownCandidate(t *testing.T) {
	cfg, err := routing.ParseConfig(map[string]interface{}{
		"classes": map[string]interface{}{
			"balanced": []interface{}{"claude:opus", "codex:fixture-sol"},
		},
	})
	require.NoError(t, err)

	t.Run("mixed known and unknown still filters known colliding family", func(t *testing.T) {
		dec, err := routing.Resolve(routing.Input{
			EntityType: "feature", Step: "approval", StepClass: modelclass.Balanced,
			IndependentOf: []string{"task.development"},
			Authors: []routing.Author{
				{Launcher: "claude", RequestedModel: "opus"},
				{Launcher: "claude"},
			},
			Config: cfg,
		})
		require.NoError(t, err)
		assert.Equal(t, "codex:fixture-sol", dec.Chosen.String())
		assert.Equal(t, routing.IndependenceUnverifiedUnknown, dec.Independence)
		assert.Contains(t, dec.Notice, "independence unverified")
		require.Len(t, dec.Skipped, 1)
		assert.Equal(t, routing.SkipReasonSameFamily, dec.Skipped[0].Reason)
	})

	t.Run("unknown chosen candidate model yields unverified_unknown_model", func(t *testing.T) {
		dec, err := routing.Resolve(routing.Input{
			EntityType: "feature", Step: "approval",
			IndependentOf: []string{"task.development"},
			Authors:       []routing.Author{{RequestedModel: "opus"}},
		})
		require.NoError(t, err)
		assert.Equal(t, "claude", dec.Chosen.String())
		assert.Equal(t, routing.IndependenceUnverifiedUnknown, dec.Independence)
		assert.Contains(t, dec.Notice, "independence unverified")
	})
}

func TestTC18_ValidateOverrideReasonBoundaries(t *testing.T) {
	multibyte := "ok \"quoted\"\n日本語"
	pad500 := multibyte + strings.Repeat("a", 500-len(multibyte))
	require.Equal(t, 500, len(pad500))

	cases := []struct {
		name    string
		reason  string
		wantErr bool
	}{
		{name: "empty_0_bytes", reason: "", wantErr: true},
		{name: "min_1_byte", reason: "x", wantErr: false},
		{name: "max_500_bytes_utf8", reason: pad500, wantErr: false},
		{name: "over_501_bytes", reason: pad500 + "b", wantErr: true},
		{name: "invalid_utf8", reason: "\xff\xfe", wantErr: true},
		{name: "embedded_nul", reason: "ok\x00more", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := routing.ValidateOverrideReason(tc.reason)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestTC18_Resolve_AllowSameModelRules(t *testing.T) {
	t.Run("allow_same_model without override fails", func(t *testing.T) {
		_, err := routing.Resolve(routing.Input{
			EntityType: "feature", Step: "approval", StepClass: modelclass.Balanced,
			IndependentOf: []string{"task.development"}, AllowSameModel: "owner ok",
		})
		require.ErrorContains(t, err, "--route")
	})

	t.Run("allow_same_model empty set with override fails", func(t *testing.T) {
		_, err := routing.Resolve(routing.Input{
			EntityType: "feature", Step: "approval", StepClass: modelclass.Balanced,
			Override: "claude:opus", AllowSameModelSet: true,
		})
		require.Error(t, err)
	})

	t.Run("colliding override preserves reason byte-exact", func(t *testing.T) {
		exact := "  owner ok \"quoted\"\n日本語  "
		dec, err := routing.Resolve(routing.Input{
			EntityType: "feature", Step: "approval", StepClass: modelclass.Balanced,
			IndependentOf: []string{"task.development"}, Authors: []routing.Author{{RequestedModel: "opus"}},
			Override: "claude:opus", AllowSameModel: exact,
		})
		require.NoError(t, err)
		assert.Equal(t, routing.IndependenceOverridden, dec.Independence)
		assert.Equal(t, exact, dec.OverrideReason)
		assert.Nil(t, dec.Block)
	})

	t.Run("non-colliding override stays verified", func(t *testing.T) {
		dec, err := routing.Resolve(routing.Input{
			EntityType: "feature", Step: "approval", StepClass: modelclass.Balanced,
			IndependentOf: []string{"task.development"}, Authors: []routing.Author{{RequestedModel: "opus"}},
			Override: "codex:fixture-sol", AllowSameModel: "owner ok",
		})
		require.NoError(t, err)
		assert.Equal(t, routing.IndependenceVerified, dec.Independence)
		assert.Empty(t, dec.OverrideReason)
	})
}

func TestTC22_Resolve_NonStrictRows(t *testing.T) {
	sonnetAuthor := []routing.Author{{Launcher: "claude", RequestedModel: "sonnet"}}

	t.Run("row1_no_independent_of", func(t *testing.T) {
		dec, err := routing.Resolve(routing.Input{
			EntityType: "feature", Step: "qa", StepClass: modelclass.Balanced, Authors: sonnetAuthor,
		})
		require.NoError(t, err)
		assert.Equal(t, routing.IndependenceNotRequired, dec.Independence)
		assert.Empty(t, dec.Notice)
	})

	t.Run("row6_stock_single_route_degrades", func(t *testing.T) {
		dec, err := routing.Resolve(routing.Input{
			EntityType: "feature", Step: "approval", StepClass: modelclass.Balanced,
			IndependentOf: []string{"task.development"}, Authors: sonnetAuthor,
		})
		require.NoError(t, err)
		assert.Equal(t, "claude:sonnet", dec.Chosen.String())
		assert.Equal(t, routing.IndependenceUnverifiedSingleRoute, dec.Independence)
		assert.Equal(t, routing.NoticeUnverifiedSingleRoute, dec.Notice)
		assert.Nil(t, dec.Block)
	})

	t.Run("row7_stock_single_route_different_author_verified", func(t *testing.T) {
		dec, err := routing.Resolve(routing.Input{
			EntityType: "feature", Step: "approval", StepClass: modelclass.Balanced,
			IndependentOf: []string{"task.development"},
			Authors:       []routing.Author{{Launcher: "codex", RequestedModel: "fixture-terra"}},
		})
		require.NoError(t, err)
		assert.Equal(t, routing.IndependenceVerified, dec.Independence)
		assert.Empty(t, dec.Notice)
	})
}

func TestTC22_Resolve_StrictPauseMatrix(t *testing.T) {
	sonnetAuthor := []routing.Author{{Launcher: "claude", RequestedModel: "sonnet"}}
	strictCases := []struct {
		name     string
		cfgRaw   map[string]interface{}
		override string
		wantDrop []string
	}{
		{"row4_two_route_same_family_pauses", map[string]interface{}{"classes": map[string]interface{}{"balanced": []interface{}{"claude:sonnet", "claude:sonnet-alt"}}}, "", []string{"claude:sonnet", "claude:sonnet-alt"}},
		{"row4_project_steps_single_route_pauses", map[string]interface{}{"steps": map[string]interface{}{"feature.approval": "claude:sonnet"}}, "", []string{"claude:sonnet"}},
		{"row4_project_classes_single_route_pauses", map[string]interface{}{"classes": map[string]interface{}{"balanced": []interface{}{"claude:sonnet"}}}, "", []string{"claude:sonnet"}},
		{"row4_flag_override_collision_pauses", nil, "claude:sonnet", []string{"claude:sonnet"}},
	}

	for _, tc := range strictCases {
		t.Run(tc.name, func(t *testing.T) {
			var cfg *routing.Config
			if tc.cfgRaw != nil {
				var err error
				cfg, err = routing.ParseConfig(tc.cfgRaw)
				require.NoError(t, err)
			}
			dec, err := routing.Resolve(routing.Input{
				EntityType: "feature", Step: "approval", StepClass: modelclass.Balanced,
				IndependentOf: []string{"task.development"}, Authors: sonnetAuthor,
				Config: cfg, Override: tc.override,
			})
			require.NoError(t, err)
			require.NotNil(t, dec.Block)
			assert.Equal(t, routing.BlockReasonNoIndependentRoute, dec.Block.Reason)
			assert.Contains(t, dec.Block.Detail, "claude-sonnet")
			for _, route := range tc.wantDrop {
				assert.Contains(t, dec.Block.Detail, route)
			}
			assert.True(t, dec.Chosen.IsZero())
		})
	}
}
