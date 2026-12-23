package gatepersist

import (
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// TestValidateKickbacks_TargetEntityWorkflowMembership table-tests the
// target-entity workflow-membership check per feature.md's verification
// plan: valid target status, invalid/unknown target status, and (via the
// coordinator-level tests) idempotent vs. conflicting retry.
type kickbackMembershipCase struct {
	name           string
	kickbacks      []gateresult.Kickback
	mainEntityType models.EntityType
	mainEntity     string
	validator      *fakeStatusValidator
	resolver       *fakeIdentityResolver
	wantErr        bool
	wantKind       string // "" | "invalid_status" | "targets_main"
}

func kickbackWorkflowMembershipCases() []kickbackMembershipCase {
	return append(kickbackStatusValidationCases(), kickbackAliasAndRepoCases()...)
}

func kickbackStatusValidationCases() []kickbackMembershipCase {
	return []kickbackMembershipCase{
		{
			name:           "valid target status is accepted",
			kickbacks:      []gateresult.Kickback{{EntityKey: "T-E01-F01-001", TargetStatus: "todo", Reason: "r"}},
			mainEntityType: models.EntityTypeFeature,
			mainEntity:     "E01-F02",
			validator:      newFakeStatusValidator().allow(models.EntityTypeTask, "todo"),
		},
		{
			name:           "omitted target status is accepted for server-side derivation",
			kickbacks:      []gateresult.Kickback{{EntityKey: "T-E01-F01-001", Reason: "r"}},
			mainEntityType: models.EntityTypeFeature,
			mainEntity:     "E01-F02",
			validator:      newFakeStatusValidator().allow(models.EntityTypeTask, "todo"),
		},
		{
			name:           "unknown target status is rejected",
			kickbacks:      []gateresult.Kickback{{EntityKey: "T-E01-F01-001", TargetStatus: "not_a_status", Reason: "r"}},
			mainEntityType: models.EntityTypeFeature,
			mainEntity:     "E01-F02",
			validator:      newFakeStatusValidator().allow(models.EntityTypeTask, "todo"),
			wantErr:        true,
			wantKind:       "invalid_status",
		},
		{
			name:           "kickback targeting the bound main entity is rejected regardless of status validity",
			kickbacks:      []gateresult.Kickback{{EntityKey: "E01-F02", TargetStatus: "todo", Reason: "r"}},
			mainEntityType: models.EntityTypeFeature,
			mainEntity:     "E01-F02",
			validator:      newFakeStatusValidator().allow(models.EntityTypeFeature, "todo"),
			wantErr:        true,
			wantKind:       "targets_main",
		},
		{
			name:           "unrecognized key shape is rejected",
			kickbacks:      []gateresult.Kickback{{EntityKey: "not-a-key-shape", TargetStatus: "todo", Reason: "r"}},
			mainEntityType: models.EntityTypeFeature,
			mainEntity:     "E01-F02",
			validator:      newFakeStatusValidator().allow(models.EntityTypeTask, "todo"),
			wantErr:        true,
		},
	}
}

func kickbackAliasAndRepoCases() []kickbackMembershipCase {
	return []kickbackMembershipCase{
		{
			name:           "slugged alias of the bound main entity is rejected regardless of status validity",
			kickbacks:      []gateresult.Kickback{{EntityKey: "T-E01-F02-003-some-descriptive-slug", TargetStatus: "todo", Reason: "r"}},
			mainEntityType: models.EntityTypeTask,
			mainEntity:     "T-E01-F02-003",
			validator:      newFakeStatusValidator().allow(models.EntityTypeTask, "todo"),
			wantErr:        true,
			wantKind:       "targets_main",
		},
		{
			name:           "short-form task alias of the bound main entity is rejected",
			kickbacks:      []gateresult.Kickback{{EntityKey: "E01-F02-003", TargetStatus: "todo", Reason: "r"}},
			mainEntityType: models.EntityTypeTask,
			mainEntity:     "T-E01-F02-003",
			validator:      newFakeStatusValidator().allow(models.EntityTypeTask, "todo"),
			wantErr:        true,
			wantKind:       "targets_main",
		},
		{
			name:           "bare feature-suffix alias of the bound main entity is rejected via repository-backed identity",
			kickbacks:      []gateresult.Kickback{{EntityKey: "F05", TargetStatus: "todo", Reason: "r"}},
			mainEntityType: models.EntityTypeFeature,
			mainEntity:     "E34-F05",
			validator:      newFakeStatusValidator().allow(models.EntityTypeFeature, "todo"),
			resolver:       newFakeIdentityResolver().alias(models.EntityTypeFeature, "F05", "E34-F05"),
			wantErr:        true,
			wantKind:       "targets_main",
		},
		{
			name:           "kickback target that does not resolve in the repository is rejected",
			kickbacks:      []gateresult.Kickback{{EntityKey: "T-E01-F03-009", TargetStatus: "todo", Reason: "r"}},
			mainEntityType: models.EntityTypeFeature,
			mainEntity:     "E01-F02",
			validator:      newFakeStatusValidator().allow(models.EntityTypeTask, "todo"),
			resolver:       newFakeIdentityResolver().notFound(models.EntityTypeTask, "T-E01-F03-009"),
			wantErr:        true,
		},
		{
			name:           "two kickbacks resolving to the same real entity via repository-backed identity are rejected",
			mainEntityType: models.EntityTypeFeature,
			mainEntity:     "E01-F02",
			kickbacks:      []gateresult.Kickback{{EntityKey: "F05", TargetStatus: "todo", Reason: "first"}, {EntityKey: "E34-F05", TargetStatus: "in_progress", Reason: "second"}},
			validator:      newFakeStatusValidator().allow(models.EntityTypeFeature, "todo", "in_progress"),
			resolver:       newFakeIdentityResolver().alias(models.EntityTypeFeature, "F05", "E34-F05"),
			wantErr:        true,
		},
	}
}

func TestValidateKickbacks_TargetEntityWorkflowMembership(t *testing.T) {
	for _, tt := range kickbackWorkflowMembershipCases() {
		t.Run(tt.name, func(t *testing.T) {
			resolver := tt.resolver
			if resolver == nil {
				resolver = newFakeIdentityResolver()
			}
			_, err := validateKickbacks(context.Background(), tt.kickbacks, tt.mainEntityType, tt.mainEntity, tt.validator, resolver)
			if tt.wantErr && err == nil {
				t.Fatalf("expected an error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantKind == "invalid_status" {
				var kerr *KickbackValidationError
				if !errors.As(err, &kerr) {
					t.Fatalf("expected *KickbackValidationError, got %T: %v", err, err)
				}
			}
		})
	}
}

func TestValidateKickbacks_TechDebtAllowedAndIdeaRejected(t *testing.T) {
	t.Run("tech_debt allowed", func(t *testing.T) {
		got, err := validateKickbacks(
			context.Background(),
			[]gateresult.Kickback{{EntityKey: "TD-001", TargetStatus: "todo", Reason: "follow-up"}},
			models.EntityTypeFeature,
			"E01-F02",
			newFakeStatusValidator().allow(models.EntityTypeTechDebt, "todo"),
			newFakeIdentityResolver(),
		)
		if err != nil {
			t.Fatalf("expected tech_debt kickback to be allowed, got error: %v", err)
		}
		if got["TD-001"] != models.EntityTypeTechDebt {
			t.Fatalf("got entity type %q, want %q", got["TD-001"], models.EntityTypeTechDebt)
		}
	})

	t.Run("idea rejected", func(t *testing.T) {
		_, err := validateKickbacks(
			context.Background(),
			[]gateresult.Kickback{{EntityKey: "I-2026-01-01-01", TargetStatus: "new", Reason: "not kickbackable"}},
			models.EntityTypeFeature,
			"E01-F02",
			newFakeStatusValidator().allow(models.EntityTypeIdea, "new"),
			newFakeIdentityResolver(),
		)
		if err == nil {
			t.Fatal("expected idea kickback to be rejected, got nil error")
		}
	})
}

func TestKickbackReasonTokenRoundTrip(t *testing.T) {
	subID := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"  // 64 hex chars, like a real sha256 suboperation ID
	digest := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" // 64 hex chars, like a real sha256 content digest
	runID := "run-abc123"
	reason := buildKickbackReason("please fix the caller", subID, digest, runID)
	gotSub, gotDigest, gotRunID, ok := parseKickbackToken(reason)
	if !ok {
		t.Fatalf("expected token to parse from %q", reason)
	}
	if gotSub != subID {
		t.Fatalf("parseKickbackToken() subID = %q, want %q", gotSub, subID)
	}
	if gotDigest != digest {
		t.Fatalf("parseKickbackToken() digest = %q, want %q", gotDigest, digest)
	}
	if gotRunID != runID {
		t.Fatalf("parseKickbackToken() runID = %q, want %q", gotRunID, runID)
	}
}

func TestKickbackReasonTokenAbsent(t *testing.T) {
	if _, _, _, ok := parseKickbackToken("a plain reason with no token"); ok {
		t.Fatalf("expected no token to be found")
	}
}
