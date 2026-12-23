package keys

import "testing"

type widenedKeyCase struct {
	name       string
	input      string
	wantType   EntityType
	wantNorm   string
	wantSlug   string
	wantFormat string
}

var widenedEntityTypeCases = []widenedKeyCase{
	{name: "epic", input: "E07", wantType: EntityTypeEpic, wantNorm: "E07", wantFormat: "E07"},
	{name: "feature full", input: "E07-F01", wantType: EntityTypeFeature, wantNorm: "E07-F01", wantFormat: "E07-F01"},
	{name: "feature suffix", input: "F01", wantType: EntityTypeFeature, wantNorm: "F01", wantFormat: "F01"},
	{name: "task full", input: "T-E07-F01-001", wantType: EntityTypeTask, wantNorm: "T-E07-F01-001", wantFormat: "T-E07-F01-001"},
	{name: "task short", input: "E07-F01-001", wantType: EntityTypeTask, wantNorm: "T-E07-F01-001", wantFormat: "T-E07-F01-001"},
	{name: "bug", input: "B001", wantType: EntityTypeBug, wantNorm: "B001", wantFormat: "B001"},
	{name: "change", input: "CC-001", wantType: EntityTypeChange, wantNorm: "CC-001", wantFormat: "CC-001"},
	{name: "sprint", input: "S001", wantType: EntityTypeSprint, wantNorm: "S001", wantFormat: "S001"},
	{name: "question", input: "Q001", wantType: EntityTypeQuestion, wantNorm: "Q001", wantFormat: "Q001"},
	{name: "tech_debt upper", input: "TD-001", wantType: EntityTypeTechDebt, wantNorm: "TD-001", wantFormat: "TD-001"},
	{name: "tech_debt lower", input: "td-042", wantType: EntityTypeTechDebt, wantNorm: "TD-042", wantFormat: "TD-042"},
	{name: "idea upper", input: "I-2026-01-01-01", wantType: EntityTypeIdea, wantNorm: "I-2026-01-01-01", wantFormat: "I-2026-01-01-01"},
	{name: "idea lower", input: "i-2026-12-31-99", wantType: EntityTypeIdea, wantNorm: "I-2026-12-31-99", wantFormat: "I-2026-12-31-99"},
}

var digitLeadingSlugCases = []widenedKeyCase{
	{name: "epic digit slug", input: "E07-2fa-login", wantType: EntityTypeEpic, wantNorm: "E07", wantSlug: "2fa-login", wantFormat: "E07"},
	{name: "feature suffix digit slug", input: "F01-2fa", wantType: EntityTypeFeature, wantNorm: "F01", wantSlug: "2fa", wantFormat: "F01"},
	{name: "feature full digit slug", input: "E07-F01-2fa", wantType: EntityTypeFeature, wantNorm: "E07-F01", wantSlug: "2fa", wantFormat: "E07-F01"},
	{name: "task short digit slug", input: "E07-F01-001-2fa", wantType: EntityTypeTask, wantNorm: "T-E07-F01-001", wantSlug: "2fa", wantFormat: "T-E07-F01-001"},
	{name: "task full digit slug", input: "T-E07-F01-001-2fa", wantType: EntityTypeTask, wantNorm: "T-E07-F01-001", wantSlug: "2fa", wantFormat: "T-E07-F01-001"},
}

var malformedSlugCases = []string{
	"E07-",
	"E07--foo",
	"E07-foo-",
	"E07-F01-001-",
	"E07-F01-001-a--b",
	"E07-foo_bar",
	"TD-1",
	"TD-0001",
	"TD-001-extra",
	"I-2026-1-01-01",
	"I-2026-01-01-1",
	"I-2026-01-01-01-extra",
}

func assertParsedKeyCase(t *testing.T, ks *KeyService, tc widenedKeyCase) {
	t.Helper()
	got := ks.Parse(tc.input)
	if got.EntityType != tc.wantType {
		t.Errorf("Parse(%q).EntityType = %q, want %q", tc.input, got.EntityType, tc.wantType)
	}
	if got.Normalized != tc.wantNorm {
		t.Errorf("Parse(%q).Normalized = %q, want %q", tc.input, got.Normalized, tc.wantNorm)
	}
	if got.Slug != tc.wantSlug {
		t.Errorf("Parse(%q).Slug = %q, want %q", tc.input, got.Slug, tc.wantSlug)
	}
	if gotFmt := ks.Format(got); gotFmt != tc.wantFormat {
		t.Errorf("Format(Parse(%q)) = %q, want %q", tc.input, gotFmt, tc.wantFormat)
	}
}

func TestKeyService_WidenedTypesAndDigitLeadingSlugs(t *testing.T) {
	ks := NewKeyService()

	for _, tc := range append(widenedEntityTypeCases, digitLeadingSlugCases...) {
		t.Run(tc.name, func(t *testing.T) {
			assertParsedKeyCase(t, ks, tc)
		})
	}

	for _, bad := range malformedSlugCases {
		t.Run("reject/"+bad, func(t *testing.T) {
			got := ks.Parse(bad)
			if got.EntityType != EntityTypeUnknown {
				t.Errorf("Parse(%q).EntityType = %q, want %q", bad, got.EntityType, EntityTypeUnknown)
			}
		})
	}

	t.Run("tech_debt fields and empty format", func(t *testing.T) {
		got := ks.Parse("TD-042")
		if got.TechDebtNum != "042" {
			t.Errorf("TechDebtNum = %q, want 042", got.TechDebtNum)
		}
		if fmtEmpty := ks.Format(ParsedKey{EntityType: EntityTypeTechDebt}); fmtEmpty != "" {
			t.Errorf("Format(empty tech_debt) = %q, want empty", fmtEmpty)
		}
	})

	t.Run("idea fields and empty format", func(t *testing.T) {
		got := ks.Parse("I-2026-12-31-99")
		if got.IdeaDate != "2026-12-31" || got.IdeaNum != "99" {
			t.Errorf("IdeaDate=%q IdeaNum=%q, want 2026-12-31 and 99", got.IdeaDate, got.IdeaNum)
		}
		if fmtEmpty := ks.Format(ParsedKey{EntityType: EntityTypeIdea}); fmtEmpty != "" {
			t.Errorf("Format(empty idea) = %q, want empty", fmtEmpty)
		}
	})
}
