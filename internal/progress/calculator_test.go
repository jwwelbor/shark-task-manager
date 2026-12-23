package progress

import (
	"math"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/config"
)

func assertProgressEqual(t *testing.T, got, want *ProgressInfo) {
	t.Helper()
	const eps = 1e-9
	if math.Abs(got.WeightedPct-want.WeightedPct) > eps {
		t.Errorf("WeightedPct = %.12f, want %.12f", got.WeightedPct, want.WeightedPct)
	}
	if math.Abs(got.CompletionPct-want.CompletionPct) > eps {
		t.Errorf("CompletionPct = %.12f, want %.12f", got.CompletionPct, want.CompletionPct)
	}
	if got.WeightedRatio != want.WeightedRatio {
		t.Errorf("WeightedRatio = %q, want %q", got.WeightedRatio, want.WeightedRatio)
	}
	if got.CompletionRatio != want.CompletionRatio {
		t.Errorf("CompletionRatio = %q, want %q", got.CompletionRatio, want.CompletionRatio)
	}
	if got.TotalTasks != want.TotalTasks {
		t.Errorf("TotalTasks = %d, want %d", got.TotalTasks, want.TotalTasks)
	}
}

func testWorkflowConfig() *config.WorkflowConfig {
	return &config.WorkflowConfig{
		StatusMetadata: map[string]config.StatusMetadata{
			"draft":              {ProgressWeight: 0.0},
			"in_development":     {ProgressWeight: 0.5},
			"ready_for_approval": {ProgressWeight: 0.9},
			"almost_done":        {ProgressWeight: 0.99},
			"completed":          {ProgressWeight: 1.0},
			"over_complete":      {ProgressWeight: 1.2},
			"cancelled":          {ProgressWeight: 0.5, ExcludeFromProgress: true},
			"partial_third":      {ProgressWeight: 0.33},
		},
	}
}

type progressCase struct {
	name   string
	counts map[string]int
	cfg    *config.WorkflowConfig
	want   *ProgressInfo
}

func runProgressCases(t *testing.T, cases []progressCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertProgressEqual(t, CalculateProgress(tc.counts, tc.cfg), tc.want)
		})
	}
}

func TestCalculateProgress_EmptyAndZeroWeight(t *testing.T) {
	cfg := testWorkflowConfig()
	runProgressCases(t, []progressCase{
		{"nil counts with config", nil, cfg, &ProgressInfo{WeightedRatio: "0/0", CompletionRatio: "0/0"}},
		{"empty counts with config", map[string]int{}, cfg, &ProgressInfo{WeightedRatio: "0/0", CompletionRatio: "0/0"}},
		{"zero counts entries", map[string]int{"completed": 0, "draft": 0}, cfg, &ProgressInfo{WeightedRatio: "0/0", CompletionRatio: "0/0"}},
		{"only excluded statuses", map[string]int{"cancelled": 3}, cfg, &ProgressInfo{WeightedRatio: "0/0", CompletionRatio: "0/0"}},
		{"zero-weight non-empty set", map[string]int{"draft": 3, "unknown_status": 2}, cfg, &ProgressInfo{WeightedRatio: "0.0/5", CompletionRatio: "0/5", TotalTasks: 5}},
		{"config with nil StatusMetadata", map[string]int{"completed": 2, "draft": 1}, &config.WorkflowConfig{}, &ProgressInfo{WeightedRatio: "0.0/3", CompletionRatio: "0/3", TotalTasks: 3}},
	})
}

func TestCalculateProgress_MixedAndExcluded(t *testing.T) {
	cfg := testWorkflowConfig()
	runProgressCases(t, []progressCase{
		{
			name:   "mixed statuses doc example",
			counts: map[string]int{"completed": 2, "ready_for_approval": 1, "in_development": 1, "draft": 1},
			cfg:    cfg,
			want:   &ProgressInfo{WeightedPct: 68.0, CompletionPct: 40.0, WeightedRatio: "3.4/5", CompletionRatio: "2/5", TotalTasks: 5},
		},
		{
			name:   "excluded status ignored in numerator and denominator",
			counts: map[string]int{"completed": 1, "in_development": 1, "cancelled": 5},
			cfg:    cfg,
			want:   &ProgressInfo{WeightedPct: 75.0, CompletionPct: 50.0, WeightedRatio: "1.5/2", CompletionRatio: "1/2", TotalTasks: 2},
		},
		{
			name:   "unknown status counts in denominator with zero weight",
			counts: map[string]int{"completed": 1, "unknown_status": 1},
			cfg:    cfg,
			want:   &ProgressInfo{WeightedPct: 50.0, CompletionPct: 50.0, WeightedRatio: "1.0/2", CompletionRatio: "1/2", TotalTasks: 2},
		},
		{
			name:   "all completed",
			counts: map[string]int{"completed": 4},
			cfg:    cfg,
			want:   &ProgressInfo{WeightedPct: 100.0, CompletionPct: 100.0, WeightedRatio: "4.0/4", CompletionRatio: "4/4", TotalTasks: 4},
		},
	})
}

func TestCalculateProgress_BoundariesAndRounding(t *testing.T) {
	cfg := testWorkflowConfig()
	runProgressCases(t, []progressCase{
		{
			name:   "weight threshold below and above one",
			counts: map[string]int{"almost_done": 1, "completed": 1, "over_complete": 1},
			cfg:    cfg,
			want: &ProgressInfo{
				WeightedPct:     (0.99 + 1.0 + 1.2) / 3.0 * 100.0,
				CompletionPct:   2.0 / 3.0 * 100.0,
				WeightedRatio:   "3.2/3",
				CompletionRatio: "2/3",
				TotalTasks:      3,
			},
		},
		{
			name:   "repeating decimal and ratio rounding",
			counts: map[string]int{"partial_third": 2, "draft": 1},
			cfg:    cfg,
			want:   &ProgressInfo{WeightedPct: 22.0, CompletionPct: 0.0, WeightedRatio: "0.7/3", CompletionRatio: "0/3", TotalTasks: 3},
		},
	})
}

func TestCalculateProgress_NilConfigFallback(t *testing.T) {
	tests := []struct {
		name   string
		counts map[string]int
		want   *ProgressInfo
	}{
		{
			name:   "empty counts",
			counts: map[string]int{},
			want:   &ProgressInfo{WeightedRatio: "0/0", CompletionRatio: "0/0"},
		},
		{
			name: "completed and archived count as full weight",
			counts: map[string]int{
				"completed":   1,
				"archived":    1,
				"in_progress": 1,
				"cancelled":   1,
			},
			want: &ProgressInfo{
				WeightedPct:     50.0,
				CompletionPct:   50.0,
				WeightedRatio:   "2.0/4",
				CompletionRatio: "2/4",
				TotalTasks:      4,
			},
		},
		{
			name: "one third repeating percentage",
			counts: map[string]int{
				"completed": 1,
				"todo":      2,
			},
			want: &ProgressInfo{
				WeightedPct:     100.0 / 3.0,
				CompletionPct:   100.0 / 3.0,
				WeightedRatio:   "1.0/3",
				CompletionRatio: "1/3",
				TotalTasks:      3,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProgressEqual(t, CalculateProgress(tt.counts, nil), tt.want)
		})
	}
}
