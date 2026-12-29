package gatepersist

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/gateresult"
	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
	"github.com/jwwelbor/shark-task-manager/internal/services"
)

// ErrInvalidKickbackDirective marks a worker-supplied kickback directive
// rejected during validation or route preflight (invalid entity key, target
// status, main-entity/duplicate collision, nonexistent target entity, or
// mismatched rework route). Storage/DB failures, Question blocks, and replay
// conflicts do not wrap this sentinel.
var ErrInvalidKickbackDirective = errors.New("gatepersist: invalid kickback directive")

// KickbackQuestionBlockedError reports an open or answering Question that
// blocks a child review-rework transition.
type KickbackQuestionBlockedError struct {
	EntityKey   string
	QuestionKey string
}

func (e *KickbackQuestionBlockedError) Error() string {
	return fmt.Sprintf("gatepersist: kickback target %s is blocked by Question %s", e.EntityKey, e.QuestionKey)
}

// KickbackValidationError reports that a kickback's target_status is not a
// status/outcome defined in its target entity's own configured workflow —
// the target-entity workflow-membership check internal/gateresult's package
// doc defers to this coordinator (REQ-F-002). Every kickback is checked
// before any write, so a single invalid kickback rejects the whole result
// without partial mutation.
type KickbackValidationError struct {
	EntityKey    string
	TargetStatus string
}

func (e *KickbackValidationError) Error() string {
	return fmt.Sprintf("gatepersist: kickback target entity %s has no configured status/outcome %q in its workflow", e.EntityKey, e.TargetStatus)
}

// Unwrap reports ErrInvalidKickbackDirective so callers can classify kickback
// validation errors via errors.Is without inspecting error text.
func (e *KickbackValidationError) Unwrap() error {
	return ErrInvalidKickbackDirective
}

// KickbackConflictError reports that a durable kickback record already
// exists for this suboperation ID with different target status or reason
// than the one now being applied — a conflicting replay, which must fail
// closed rather than silently reapplying different content under an ID
// already recorded complete (REQ-F-003).
type KickbackConflictError struct {
	EntityKey string
}

func (e *KickbackConflictError) Error() string {
	return fmt.Sprintf("gatepersist: kickback for entity %s already durably recorded with different target status or reason; conflicting replay rejected", e.EntityKey)
}

// kickbackEntityType resolves the entity type of a kickback's target key
// from its key shape (e.g. "T-E07-F01-002" -> task, "E07-F02" -> feature).
// An unrecognized key shape is itself a validation failure — a kickback
// cannot target an entity this system cannot address.
func kickbackEntityType(entityKey string) (models.EntityType, error) {
	ks := keys.NewKeyService()
	detected := ks.DetectEntityType(entityKey)
	if detected == keys.EntityTypeUnknown {
		return "", fmt.Errorf("%w: kickback entity key %q does not match any known entity key shape", ErrInvalidKickbackDirective, entityKey)
	}
	entityType := models.EntityType(string(detected))
	if entityType == models.EntityTypeIdea || !models.ValidEntityTypes[entityType] {
		return "", fmt.Errorf("%w: kickback entity key %q resolved to unsupported entity type %q", ErrInvalidKickbackDirective, entityKey, detected)
	}
	return entityType, nil
}

// validateKickbacks checks every kickback's target-entity workflow
// membership up front, before any write, per the acceptance criterion "a
// kickback targeting an invalid status for its target entity's workflow is
// rejected without partial mutation." It returns the resolved entity type
// for each kickback (by entity key) so the caller does not re-derive it.
//
// It also re-checks, in two layers, that no kickback targets the bound main
// entity — internal/gateresult.ValidateRole already enforces a syntactic
// version of this role-independently before this package is reached, but a
// gate worker must never be able to bypass the guarded main-entity
// transition through a kickback, so this coordinator does not trust that
// upstream check alone:
//
//  1. A cheap syntactic (keys.KeyService.Normalize) comparison, same as
//     ValidateRole's — catches slugged/short-form/T-prefixed aliases without
//     a repository round-trip.
//  2. The AUTHORITATIVE check: resolve both the main entity and every
//     kickback target through resolver (IdentityResolver), the same
//     repository-backed key resolution production transitions use, and
//     compare resolved (entityType, id). Normalize alone cannot fold every
//     alias production resolution folds — e.g. a feature's bare "F05"
//     suffix has no epic context for Normalize to fold into "E34-F05", but
//     FeatureRepository.GetByKey's suffix-match resolves both to the same
//     row (code-review round 12 finding, reopening round 11's fix for
//     feature-typed gates specifically). Every kickback is resolved
//     (not only same-type ones), so an unresolvable kickback target also
//     fails closed here, before any write.
//
// It also rejects, via the SAME resolver-backed (entityType, id) comparison,
// any two kickbacks within this result that resolve to the same real
// entity — the authoritative counterpart of gateresult.Validate()'s own
// Normalize-based kickback-entity_key dedup, which is syntactic-only for the
// same reason ValidateRole's main-entity check is (code-review round 12
// finding: two aliases of one real entity must not each get an
// independently-applied kickback transition).
type resolvedIdentity struct {
	entityType models.EntityType
	id         int64
}

func validateKickbacks(ctx context.Context, kickbacks []gateresult.Kickback, mainEntityType models.EntityType, mainEntityKey string, validator StatusValidator, resolver IdentityResolver) (map[string]models.EntityType, error) {
	return validateKickbacksWithTx(ctx, nil, kickbacks, mainEntityType, mainEntityKey, validator, resolver)
}

func validateKickbacksWithTx(ctx context.Context, tx *sql.Tx, kickbacks []gateresult.Kickback, mainEntityType models.EntityType, mainEntityKey string, validator StatusValidator, resolver IdentityResolver) (map[string]models.EntityType, error) {
	ks := keys.NewKeyService()
	canonicalMain := ks.Normalize(mainEntityKey)

	mainID, err := resolveEntityID(ctx, tx, resolver, mainEntityType, mainEntityKey)
	if err != nil {
		return nil, fmt.Errorf("gatepersist: resolve bound main entity %s %s: %w", mainEntityType, mainEntityKey, err)
	}

	seen := make(map[resolvedIdentity]string, len(kickbacks))
	entityTypes := make(map[string]models.EntityType, len(kickbacks))
	for _, k := range kickbacks {
		et, err := validateSingleKickback(ctx, tx, k, ks, canonicalMain, mainEntityType, mainEntityKey, mainID, validator, resolver, seen)
		if err != nil {
			return nil, err
		}
		entityTypes[k.EntityKey] = et
	}
	return entityTypes, nil
}

func resolveEntityID(ctx context.Context, tx *sql.Tx, resolver IdentityResolver, entityType models.EntityType, entityKey string) (int64, error) {
	if tx != nil {
		if txResolver, ok := resolver.(IdentityTxResolver); ok {
			return txResolver.ResolveEntityIDWithTx(ctx, tx, entityType, entityKey)
		}
		return 0, fmt.Errorf("identity resolver does not support transactions")
	}
	return resolver.ResolveEntityID(ctx, entityType, entityKey)
}

func resolveKickbackTargetID(ctx context.Context, tx *sql.Tx, resolver IdentityResolver, entityType models.EntityType, entityKey string) (int64, error) {
	id, err := resolveEntityID(ctx, tx, resolver, entityType, entityKey)
	if err != nil {
		if repoerr.IsNotFound(err) || errors.Is(err, repoerr.ErrAmbiguousKey) {
			return 0, fmt.Errorf("%w: resolve kickback entity_key %q: %w", ErrInvalidKickbackDirective, entityKey, err)
		}
		return 0, fmt.Errorf("gatepersist: resolve kickback entity_key %q: %w", entityKey, err)
	}
	return id, nil
}

func validateSingleKickback(
	ctx context.Context,
	tx *sql.Tx,
	k gateresult.Kickback,
	ks *keys.KeyService,
	canonicalMain string,
	mainEntityType models.EntityType,
	mainEntityKey string,
	mainID int64,
	validator StatusValidator,
	resolver IdentityResolver,
	seen map[resolvedIdentity]string,
) (models.EntityType, error) {
	if ks.Normalize(k.EntityKey) == canonicalMain {
		return "", fmt.Errorf("%w: kickback entity_key %q must differ from the bound main entity", ErrInvalidKickbackDirective, k.EntityKey)
	}
	entityType, err := kickbackEntityType(k.EntityKey)
	if err != nil {
		return "", err
	}
	kickbackID, err := resolveKickbackTargetID(ctx, tx, resolver, entityType, k.EntityKey)
	if err != nil {
		return "", err
	}
	if entityType == mainEntityType && kickbackID == mainID {
		return "", fmt.Errorf("%w: kickback entity_key %q resolves to the bound main entity %q via repository-backed key resolution; a kickback must target a different entity", ErrInvalidKickbackDirective, k.EntityKey, mainEntityKey)
	}
	identity := resolvedIdentity{entityType: entityType, id: kickbackID}
	if priorKey, exists := seen[identity]; exists {
		return "", fmt.Errorf("%w: kickback entity_key %q resolves to the same real entity as kickback entity_key %q via repository-backed key resolution; each kickback must target a distinct entity", ErrInvalidKickbackDirective, k.EntityKey, priorKey)
	}
	seen[identity] = k.EntityKey
	if k.TargetStatus != "" && !validator.IsValidStatus(entityType, k.TargetStatus) {
		return "", &KickbackValidationError{EntityKey: k.EntityKey, TargetStatus: k.TargetStatus}
	}
	return entityType, nil
}

// kickbackTokenPrefix marks the bounded machine-readable suboperation token
// this package embeds in a kickback transition's audit reason, per
// architecture.md step 7: "kickback reasons/history store its bounded
// machine token." It is appended after the worker-supplied human reason so
// the reason remains readable while still carrying a durable, parseable
// suboperation identity AND content digest for reconciliation (reconcile.go).
//
// The content digest is embedded alongside the suboperation ID because
// REQ-F-003 requires a conflicting replay to fail closed on a differing
// target status OR reason, not status alone (round-2 UAT rejection: the
// original token carried only the suboperation ID, so reconcile.go could
// only compare target status — TD-178's gap). op.contentDigest() already covers
// entity key, target status, AND reason (operations.go), so embedding it
// here gives reconcile.go the same full-content comparison notes already
// get via metaContentDigest.
//
// The run_id is embedded for the same reason a note's metadata carries
// metaRunID: gaterun.ComputeOperationDigest (and therefore
// operation.suboperationID) never includes run_id, so two different runs
// against the same entity/source_status/gate/envelope legitimately derive
// the identical suboperation ID. Without run_id in the token,
// reconcile.go's kickback branch could not filter candidate history records
// by the run it is reconciling for — the asymmetry with the notes branch
// two lines above it (code-review round 11 finding) — and could misread a
// DIFFERENT run's durably-applied kickback as this run's own completed
// suboperation.
const kickbackTokenPrefix = "[gatepersist:sub="

var kickbackTokenPattern = regexp.MustCompile(`\[gatepersist:sub=([0-9a-f]{64}):digest=([0-9a-f]{64}):run=([A-Za-z0-9._-]{1,128})\]`)

// buildKickbackReason appends the bounded suboperation token, content
// digest, and run ID to reason.
func buildKickbackReason(reason, suboperationID, contentDigest, runID string) string {
	return strings.TrimSpace(reason) + " " + kickbackTokenPrefix + suboperationID + ":digest=" + contentDigest + ":run=" + runID + "]"
}

// parseKickbackToken extracts the suboperation ID, content digest, and run
// ID embedded by buildKickbackReason from a history entry's Notes field, if
// present.
func parseKickbackToken(notes string) (suboperationID, contentDigest, runID string, ok bool) {
	m := kickbackTokenPattern.FindStringSubmatch(notes)
	if m == nil {
		return "", "", "", false
	}
	return m[1], m[2], m[3], true
}

func (c *Coordinator) preflightKickbacks(ctx context.Context, req Request, entityTypes map[string]models.EntityType) error {
	if len(req.Result.Kickbacks) == 0 {
		return nil
	}
	if c.ReworkRoutes == nil {
		return fmt.Errorf("gatepersist: rework route resolver is required for child kickbacks")
	}
	if c.QuestionBlocker == nil {
		return fmt.Errorf("gatepersist: QuestionBlocker is required for child kickbacks")
	}
	if c.RoutedRework == nil {
		return fmt.Errorf("gatepersist: routed rework transitioner is required for child kickbacks")
	}
	for _, kickback := range req.Result.Kickbacks {
		entityType, ok := entityTypes[kickback.EntityKey]
		if !ok {
			return fmt.Errorf("gatepersist: missing resolved entity type for kickback target %s", kickback.EntityKey)
		}
		if !c.RoutedRework.SupportsReviewReworkTarget(entityType) {
			return fmt.Errorf("gatepersist: no transaction-bound review rework path for %s targets", entityType)
		}
		if err := c.checkKickbackQuestion(ctx, entityType, kickback.EntityKey); err != nil {
			return err
		}
		if err := c.validateKickbackRoute(ctx, req, kickback, entityType); err != nil {
			return err
		}
	}
	return nil
}

func (c *Coordinator) validateKickbackRoute(ctx context.Context, req Request, kickback gateresult.Kickback, entityType models.EntityType) error {
	fromStatus, err := c.Status.CurrentStatus(ctx, entityType, kickback.EntityKey)
	if err != nil {
		return fmt.Errorf("gatepersist: read kickback source status for %s: %w", kickback.EntityKey, err)
	}
	target, err := c.ReworkRoutes.ResolveReworkOutcome(entityType, fromStatus, req.OutcomeKey)
	if err != nil {
		return fmt.Errorf("%w: resolve kickback route for %s from %s using outcome %s: %w", ErrInvalidKickbackDirective, kickback.EntityKey, fromStatus, req.OutcomeKey, err)
	}
	if !c.Validator.IsValidStatus(entityType, target) {
		return fmt.Errorf("gatepersist: configured kickback route for %s targets unknown %s status %q", kickback.EntityKey, entityType, target)
	}
	if kickback.TargetStatus != "" && !c.sameStatus(entityType, target, kickback.TargetStatus) {
		return fmt.Errorf("%w: GateResult v1 target_status %q for %s does not match configured route %q from %s on outcome %q", ErrInvalidKickbackDirective, kickback.TargetStatus, kickback.EntityKey, target, fromStatus, req.OutcomeKey)
	}
	return nil
}

func (c *Coordinator) checkKickbackQuestion(ctx context.Context, entityType models.EntityType, entityKey string) error {
	block, err := c.QuestionBlocker.Check(ctx, entityType, entityKey)
	if err != nil {
		return fmt.Errorf("gatepersist: check Question gate for kickback target %s: %w", entityKey, err)
	}
	if block != nil {
		return &KickbackQuestionBlockedError{EntityKey: entityKey, QuestionKey: block.QuestionKey}
	}
	return nil
}

func (c *Coordinator) checkKickbackQuestionWithTx(ctx context.Context, tx *sql.Tx, entityType models.EntityType, entityKey string) error {
	type questionTxChecker interface {
		CheckWithTx(ctx context.Context, tx *sql.Tx, candidateType models.EntityType, candidateKey string, candidateID int64) (*services.QuestionBlock, error)
	}
	txChecker, ok := c.QuestionBlocker.(questionTxChecker)
	if !ok {
		return fmt.Errorf("gatepersist: QuestionBlocker does not support transactions")
	}
	id, err := resolveEntityID(ctx, tx, c.Identity, entityType, entityKey)
	if err != nil {
		return fmt.Errorf("gatepersist: resolve kickback entity_key %q: %w", entityKey, err)
	}
	block, err := txChecker.CheckWithTx(ctx, tx, entityType, entityKey, id)
	if err != nil {
		return fmt.Errorf("gatepersist: check Question gate for kickback target %s: %w", entityKey, err)
	}
	if block != nil {
		return &KickbackQuestionBlockedError{EntityKey: entityKey, QuestionKey: block.QuestionKey}
	}
	return nil
}
