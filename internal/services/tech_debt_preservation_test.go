package services

// B093 plan assertion A1: UpdateTechDebt and TriageTechDebt behavior that the
// repair must preserve.

import (
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	b093BadCategory = `invalid category "bogus": must be one of code-quality, architecture, dependency, testing, performance, documentation`
	b093BadSeverity = `invalid severity "bogus": must be one of critical, high, medium, low`
)

var errB093 = errors.New("fixture failure")

// b093Item returns a stored item with every optional field set.
func b093Item(status string) *models.TechDebt {
	slug, desc, effort, path, size := "old", "old description", "S", "docs/old.md", 3
	return &models.TechDebt{
		BaseEntity: models.BaseEntity{ID: 7, Key: "TD-001", Title: "Old", Slug: &slug,
			Description: &desc, FilePath: &path, Size: &size},
		Status:         models.TechDebtStatus(status),
		Category:       models.TechDebtCategoryCodeQuality,
		Severity:       models.TechDebtSeverityMedium,
		EffortEstimate: &effort,
	}
}

// b093Repo serves one stored item and records what Update receives.
func b093Repo(status string, written *[]models.TechDebt) *mockTechDebtRepo {
	return &mockTechDebtRepo{
		getByKeyFn: func(_ context.Context, _ string) (*models.TechDebt, error) { return b093Item(status), nil },
		updateFn: func(_ context.Context, td *models.TechDebt) error {
			*written = append(*written, *td)
			return nil
		},
	}
}

func b093Ptr[T any](value T) *T { return &value }

func b093UpdateCases() map[string]struct {
	updates TechDebtUpdates
	want    func(td *models.TechDebt)
} {
	return map[string]struct {
		updates TechDebtUpdates
		want    func(td *models.TechDebt)
	}{
		"none": {TechDebtUpdates{}, func(*models.TechDebt) {}},
		"title": {TechDebtUpdates{Title: b093Ptr("New Title")}, func(td *models.TechDebt) {
			td.Title, td.Slug = "New Title", b093Ptr("new-title")
		}},
		"description": {TechDebtUpdates{Description: b093Ptr("")}, func(td *models.TechDebt) { td.Description = b093Ptr("") }},
		"category": {TechDebtUpdates{Category: b093Ptr(models.TechDebtCategoryTesting)},
			func(td *models.TechDebt) { td.Category = models.TechDebtCategoryTesting }},
		"severity": {TechDebtUpdates{Severity: b093Ptr(models.TechDebtSeverityLow)},
			func(td *models.TechDebt) { td.Severity = models.TechDebtSeverityLow }},
		"effort": {TechDebtUpdates{EffortEstimate: b093Ptr("XL")},
			func(td *models.TechDebt) { td.EffortEstimate = b093Ptr("XL") }},
		"file_path": {TechDebtUpdates{FilePath: b093Ptr("docs/new.md")},
			func(td *models.TechDebt) { td.FilePath = b093Ptr("docs/new.md") }},
		"size": {TechDebtUpdates{Size: b093Ptr(8)}, func(td *models.TechDebt) { td.Size = b093Ptr(8) }},
		"clear_size_wins": {TechDebtUpdates{Size: b093Ptr(8), ClearSize: true},
			func(td *models.TechDebt) { td.Size = nil }},
	}
}

func TestB093A1UpdateFieldBranches(t *testing.T) {
	for name, tc := range b093UpdateCases() {
		t.Run(name, func(t *testing.T) {
			var written []models.TechDebt
			svc := newTechDebtService(b093Repo("identified", &written))
			got, err := svc.UpdateTechDebt(context.Background(), "TD-001", tc.updates)
			require.NoError(t, err)
			want := b093Item("identified")
			tc.want(want)
			assert.Equal(t, want, got)
			assert.Equal(t, []models.TechDebt{*want}, written)
		})
	}
}

func TestB093A1UpdateValidationOrder(t *testing.T) {
	badCategory := b093Ptr(models.TechDebtCategory("bogus"))
	badSeverity := b093Ptr(models.TechDebtSeverity("bogus"))
	cases := map[string]struct {
		updates TechDebtUpdates
		message string
	}{
		"title_first": {TechDebtUpdates{Title: b093Ptr("  "), Category: badCategory, Severity: badSeverity},
			"tech-debt title cannot be empty"},
		"category_before_severity": {TechDebtUpdates{Category: badCategory, Severity: badSeverity}, b093BadCategory},
		"severity":                 {TechDebtUpdates{Severity: badSeverity}, b093BadSeverity},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var written []models.TechDebt
			svc := newTechDebtService(b093Repo("identified", &written))
			got, err := svc.UpdateTechDebt(context.Background(), "TD-001", tc.updates)
			require.EqualError(t, err, tc.message)
			assert.Nil(t, got)
			assert.Empty(t, written)
		})
	}
}

// b093Call runs one of the two service methods under test.
type b093Call func(svc *TechDebtService) (*models.TechDebt, error)

func b093Update(updates TechDebtUpdates) b093Call {
	return func(svc *TechDebtService) (*models.TechDebt, error) {
		return svc.UpdateTechDebt(context.Background(), "TD-001", updates)
	}
}

func b093Triage(input TriageTechDebtInput) b093Call {
	return func(svc *TechDebtService) (*models.TechDebt, error) {
		return svc.TriageTechDebt(context.Background(), "TD-001", input)
	}
}

func TestB093A1RepositoryErrors(t *testing.T) {
	lookup := &mockTechDebtRepo{getByKeyFn: func(context.Context, string) (*models.TechDebt, error) {
		return nil, errB093
	}}
	var written []models.TechDebt
	write := b093Repo("identified", &written)
	write.updateFn = func(context.Context, *models.TechDebt) error { return errB093 }
	cases := map[string]struct {
		repo    *mockTechDebtRepo
		call    b093Call
		message string
	}{
		"update_lookup": {lookup, b093Update(TechDebtUpdates{}), "failed to get tech-debt TD-001: fixture failure"},
		"triage_lookup": {lookup, b093Triage(TriageTechDebtInput{}), "failed to get tech-debt TD-001: fixture failure"},
		"update_write":  {write, b093Update(TechDebtUpdates{}), "failed to update tech-debt TD-001: fixture failure"},
		"triage_write":  {write, b093Triage(TriageTechDebtInput{}), "failed to triage tech-debt TD-001: fixture failure"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := tc.call(newTechDebtService(tc.repo))
			require.EqualError(t, err, tc.message)
			require.ErrorIs(t, err, errB093)
			assert.Nil(t, got)
		})
	}
}

// An index failure is logged and does not fail the write.
func TestB093A1IndexAfterWrite(t *testing.T) {
	calls := map[string]b093Call{
		"update": b093Update(TechDebtUpdates{}),
		"triage": b093Triage(TriageTechDebtInput{}),
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			var written []models.TechDebt
			svc := newTechDebtService(b093Repo("identified", &written))
			indexer := &mockSearchIndexer{indexErr: errB093}
			svc.SetSearchIndexer(indexer)
			got, err := call(svc)
			require.NoError(t, err)
			require.NotNil(t, got)
			assert.Len(t, written, 1)
			requireSearchIndexCall(t, indexer.indexCalls, models.EntityTypeTechDebt, 7)
		})
	}
}

func TestB093A1UpdateTagError(t *testing.T) {
	var written []models.TechDebt
	svc := newTechDebtService(b093Repo("identified", &written))
	tags := NewMockTagService()
	tags.attachManyFn = func(context.Context, models.EntityType, int64, []string) error { return errB093 }
	svc.tagSvc = tags
	indexer := &mockSearchIndexer{}
	svc.SetSearchIndexer(indexer)

	got, err := b093Update(TechDebtUpdates{Tags: []string{"cleanup"}})(svc)
	require.EqualError(t, err, "fixture failure")
	assert.Nil(t, got)
	assert.Len(t, written, 1, "tags attach after the write")
	assert.Equal(t, []string{"cleanup"}, tags.LastAttachNames)
	assert.Empty(t, indexer.indexCalls)
}

func TestB093A1TriageValidationOrder(t *testing.T) {
	cases := map[string]struct {
		input   TriageTechDebtInput
		message string
	}{
		"severity_first": {TriageTechDebtInput{Severity: "bogus", Category: "bogus"}, b093BadSeverity},
		"category":       {TriageTechDebtInput{Severity: "high", Category: "bogus"}, b093BadCategory},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var written []models.TechDebt
			got, err := b093Triage(tc.input)(newTechDebtService(b093Repo("identified", &written)))
			require.EqualError(t, err, tc.message)
			assert.Nil(t, got)
			assert.Empty(t, written)
		})
	}
}

// Triage stores the supplied fields in any status; empty flags change nothing.
func TestB093A1TriageFields(t *testing.T) {
	cases := map[string]struct {
		input    TriageTechDebtInput
		severity models.TechDebtSeverity
		category models.TechDebtCategory
		effort   string
	}{
		"all": {TriageTechDebtInput{Severity: "low", Category: "testing", EffortEstimate: "XL"},
			models.TechDebtSeverityLow, models.TechDebtCategoryTesting, "XL"},
		"none": {TriageTechDebtInput{}, models.TechDebtSeverityMedium, models.TechDebtCategoryCodeQuality, "S"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var written []models.TechDebt
			_, err := b093Triage(tc.input)(newTechDebtService(b093Repo("in_progress", &written)))
			require.NoError(t, err)
			require.Len(t, written, 1)
			assert.Equal(t, tc.severity, written[0].Severity)
			assert.Equal(t, tc.category, written[0].Category)
			assert.Equal(t, b093Ptr(tc.effort), written[0].EffortEstimate)
		})
	}
}
