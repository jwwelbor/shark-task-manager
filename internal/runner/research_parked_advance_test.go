package runner

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/jwwelbor/shark-task-manager/internal/config"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/jwwelbor/shark-task-manager/internal/test/researchrig"
)

type b119AutoRoute struct {
	name, source, action, target string
}

type b119OpposingReports struct {
	name, worker, parent string
	selected, advances   bool
}

func TestB119O7AutomaticAdvancesPreserveReportSelection(t *testing.T) {
	valid, invalid := researchrig.ValidReport, researchrig.InvalidReport
	copies := []b119OpposingReports{
		{"selected_worker_valid", valid, invalid, true, true},
		{"selected_worker_invalid", invalid, valid, true, false},
		{"unselected_parent_valid", invalid, valid, false, true},
		{"unselected_parent_invalid", valid, invalid, false, false},
	}
	for _, route := range b119AutomaticRoutes() {
		t.Run(route.name, func(t *testing.T) {
			for _, pair := range copies {
				t.Run(pair.name, func(t *testing.T) { checkB119AutomaticReports(t, route, pair) })
			}
		})
	}
}

func b119AutomaticRoutes() []b119AutoRoute {
	return []b119AutoRoute{
		{"direct_advance", "discovery", config.ActionAdvanceStatus, "design"},
		{"direct_cascade", "discovery", config.ActionCascade, "design"},
		{"parked_cascade", "shelved", config.ActionCascade, "design"},
	}
}

func checkB119AutomaticReports(t *testing.T, route b119AutoRoute, copies b119OpposingReports) {
	t.Helper()
	r := customRig(t)
	if route.source == "shelved" {
		r.ParkAlong("intake", "discovery", "shelved")
	}
	r.WriteReport(t, r.Linked, copies.worker)
	r.WriteReport(t, r.Parent, copies.parent)
	result := runB119AutomaticRoute(t, r, route, copies.selected)
	if route.source == "shelved" {
		require.Equal(t, "failed", result.Outcome)
		require.Contains(t, result.Error, "automatic exit from parking status")
		require.Equal(t, route.source, r.Status())
		r.RequireNoWrites(t)
		return
	}
	if !copies.advances {
		require.Equal(t, "failed", result.Outcome)
		require.Contains(t, result.Error, "cannot advance feature "+researchrig.Key+" from research")
		require.Equal(t, route.source, r.Status())
		r.RequireNoWrites(t)
		return
	}
	require.Empty(t, result.Error)
	requireB119RouteWrite(t, r, route.source, route.target)
}

func requireB119RouteWrite(t *testing.T, r *researchrig.Rig, source, target string) {
	t.Helper()
	require.Equal(t, target, r.Status())
	require.Len(t, r.Updates, 1)
	require.Len(t, r.History, 1)
	require.NotNil(t, r.History[0].FromStatus)
	require.Equal(t, source, *r.History[0].FromStatus)
	require.Equal(t, target, r.History[0].ToStatus)
}

func runB119AutomaticRoute(t *testing.T, r *researchrig.Rig, route b119AutoRoute, selected bool) *RunResult {
	t.Helper()
	deps := b099Deps(r.EntityTransitioner(), b099Actions(map[string]string{route.source: route.action}))
	deps.WorkflowSvc = r.Workflow()
	deps.ChildrenSvc = &MockCascadeChildrenService{
		DescribeDispatchableChildrenFunc: func(context.Context, string, string) (services.CascadeChildrenState, error) {
			return services.CascadeChildrenState{TotalChildren: 1}, nil
		},
	}
	deps.RunChild = func(context.Context, string, string, RunOptions) (*RunResult, error) {
		t.Fatal("all children are terminal, so no child should run")
		return nil, nil
	}
	deps.Dispatchers = b099Dispatch(nil, errB099)
	ctrl, err := NewRunController(deps)
	require.NoError(t, err)
	opts := RunOptions{EntityType: "feature", SessionID: "s", RunID: "b119-auto-route", ProjectRoot: r.Parent}
	if selected {
		opts.WorkingDir = r.Linked
	}
	result, err := ctrl.Run(context.Background(), researchrig.Key, opts)
	require.NoError(t, err)
	return result
}

// Automatic cascade exits from parking fail closed before choosing any target.
// Explicit worker outcomes and operator routes retain separate B119 coverage.
func TestB119O5ParkedCascadeAlwaysRefusesAutomaticExit(t *testing.T) {
	for _, tc := range []struct{ name, config string }{
		{"exempt_fail", strings.ReplaceAll(customFeatureWorkflow, "intake", "assessment")},
		{"resume_origin", strings.ReplaceAll(customFeatureWorkflow, "discovery", "analysis")},
		{"illegal_exit", b119WithUnrelatedFirst()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := researchrig.NewWith(t, researchrig.Options{FeatureWorkflow: tc.config, Status: "shelved"})
			origin, _ := r.Workflow().ForLevel("feature").GetWorkflow().GetStep("analysis")
			if origin != nil {
				r.ParkAlong("analysis", "shelved")
			} else {
				r.ParkAlong("discovery", "shelved")
			}
			result := runB119AutomaticRoute(t, r, b119AutoRoute{source: "shelved", action: config.ActionCascade}, true)
			require.Equal(t, "failed", result.Outcome)
			require.Contains(t, result.Error, "automatic exit from parking status")
			require.Equal(t, "shelved", r.Status())
			r.RequireNoWrites(t)
		})
	}
}

func b119WithUnrelatedFirst() string {
	return customFeatureWorkflow + `  abandoned:
    phase: planning
    outcomes: {pass: finished, fail: intake, blocked: shelved}
`
}
