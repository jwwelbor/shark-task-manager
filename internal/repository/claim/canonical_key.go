package claim

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/keys"
	"github.com/jwwelbor/shark-task-manager/internal/repository/dbconn"
	"github.com/jwwelbor/shark-task-manager/internal/repository/repoerr"
)

var canonicalParentTables = map[string]string{
	"epic":      "epics",
	"feature":   "features",
	"task":      "tasks",
	"bug":       "bugs",
	"change":    "change_cards",
	"idea":      "ideas",
	"tech_debt": "tech_debts",
	"question":  "questions",
	"sprint":    "sprints",
}

// ResolveCanonicalEntityKey resolves an accepted entity key alias to the
// canonical key stored in its parent table. When no parent row matches (or on
// partial test fixtures lacking parent tables), it returns (normalizedRaw,
// false, nil). Shorthand feature keys matching multiple rows return
// repoerr.ErrAmbiguousKey.
func (r *Repository) ResolveCanonicalEntityKey(ctx context.Context, entityType, entityKey string) (string, bool, error) {
	return resolveCanonicalEntityKeyWithExec(ctx, r.db, entityType, entityKey)
}

func resolveCanonicalEntityKeyWithExec(ctx context.Context, exec dbconn.QueryExecutor, entityType, entityKey string) (string, bool, error) {
	raw := normalizeClaimEntityKey(entityKey)
	if raw == "" {
		return "", false, nil
	}
	table, ok := canonicalParentTables[entityType]
	if !ok {
		return raw, false, nil
	}
	if canonical, found, err := lookupExactParentKey(ctx, exec, table, raw); err != nil {
		if isMissingParentTableError(err) {
			return raw, false, nil
		}
		return "", false, fmt.Errorf("resolve canonical %s key %q: %w", entityType, entityKey, err)
	} else if found {
		return canonical, true, nil
	}
	canonical, found, err := lookupAliasParentKey(ctx, exec, entityType, entityKey, raw)
	if err != nil {
		if isMissingParentTableError(err) {
			return raw, false, nil
		}
		return "", false, err
	}
	if found {
		return canonical, true, nil
	}
	return raw, false, nil
}

func isMissingParentTableError(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "no such table: ")
}

func lookupExactParentKey(ctx context.Context, exec dbconn.QueryExecutor, table, upperKey string) (string, bool, error) {
	var key string
	err := exec.QueryRowContext(ctx, `SELECT key FROM `+table+` WHERE UPPER(key) = ? LIMIT 1`, upperKey).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return normalizeClaimEntityKey(key), true, nil
}

func lookupSluggedParentKey(ctx context.Context, exec dbconn.QueryExecutor, table, upperCanonical, lowerSlug string) (string, bool, error) {
	var key string
	err := exec.QueryRowContext(
		ctx,
		`SELECT key FROM `+table+` WHERE UPPER(key) = ? AND LOWER(COALESCE(slug, '')) = ? LIMIT 1`,
		upperCanonical, lowerSlug,
	).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return normalizeClaimEntityKey(key), true, nil
}

func lookupAliasParentKey(ctx context.Context, exec dbconn.QueryExecutor, entityType, origKey, raw string) (string, bool, error) {
	switch entityType {
	case "task":
		return lookupTaskAliasKey(ctx, exec, raw)
	case "epic":
		return lookupEpicAliasKey(ctx, exec, raw)
	case "feature":
		return lookupFeatureAliasKey(ctx, exec, origKey, raw)
	case "change":
		return lookupChangeAliasKey(ctx, exec, raw)
	case "bug", "question", "sprint", "tech_debt":
		return lookupMiscSlugAliasKey(ctx, exec, entityType, raw)
	default:
		// ideas has no slug column and no accepted key aliases.
		return "", false, nil
	}
}

func lookupTaskAliasKey(ctx context.Context, exec dbconn.QueryExecutor, raw string) (string, bool, error) {
	parsed := keys.NewKeyService().Parse(raw)
	if parsed.EntityType != keys.EntityTypeTask {
		return "", false, nil
	}
	if parsed.Slug == "" {
		return lookupExactParentKey(ctx, exec, "tasks", parsed.Normalized)
	}
	return lookupSluggedParentKey(ctx, exec, "tasks", parsed.Normalized, parsed.Slug)
}

func lookupEpicAliasKey(ctx context.Context, exec dbconn.QueryExecutor, raw string) (string, bool, error) {
	parsed := keys.NewKeyService().Parse(raw)
	if parsed.EntityType != keys.EntityTypeEpic || parsed.Slug == "" {
		return "", false, nil
	}
	return lookupSluggedParentKey(ctx, exec, "epics", parsed.Normalized, parsed.Slug)
}

func lookupFeatureAliasKey(ctx context.Context, exec dbconn.QueryExecutor, origKey, raw string) (string, bool, error) {
	parsed := keys.NewKeyService().Parse(raw)
	if parsed.EntityType != keys.EntityTypeFeature {
		return "", false, nil
	}
	if parsed.EpicNum != "" {
		if parsed.Slug == "" {
			return "", false, nil
		}
		return lookupSluggedParentKey(ctx, exec, "features", parsed.Normalized, parsed.Slug)
	}
	return lookupUniqueFeatureShorthand(ctx, exec, origKey, "%-F"+parsed.FeatureNum, parsed.Slug)
}

func lookupUniqueFeatureShorthand(ctx context.Context, exec dbconn.QueryExecutor, origKey, likePattern, lowerSlug string) (string, bool, error) {
	q := `SELECT key FROM features WHERE UPPER(key) LIKE ?`
	args := []any{likePattern}
	if lowerSlug != "" {
		q += ` AND LOWER(COALESCE(slug, '')) = ?`
		args = append(args, lowerSlug)
	}
	q += ` ORDER BY id ASC LIMIT 2`
	rows, err := exec.QueryContext(ctx, q, args...)
	if err != nil {
		return "", false, fmt.Errorf("resolve shorthand feature key %q: %w", origKey, err)
	}
	defer func() { _ = rows.Close() }()

	var matches []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return "", false, fmt.Errorf("scan feature key match: %w", err)
		}
		matches = append(matches, normalizeClaimEntityKey(k))
	}
	if err := rows.Err(); err != nil {
		return "", false, fmt.Errorf("iterate feature key matches: %w", err)
	}
	if len(matches) == 0 {
		return "", false, nil
	}
	if len(matches) > 1 {
		return "", false, fmt.Errorf("%w: feature key %q matches multiple features; use full E##-F## key", repoerr.ErrAmbiguousKey, origKey)
	}
	return matches[0], true, nil
}

func lookupChangeAliasKey(ctx context.Context, exec dbconn.QueryExecutor, raw string) (string, bool, error) {
	if norm, err := keys.NormalizeChangeKey(raw); err == nil {
		return lookupExactParentKey(ctx, exec, "change_cards", norm)
	}
	for i := 1; i < len(raw); i++ {
		if raw[i] != '-' || i+1 >= len(raw) {
			continue
		}
		norm, err := keys.NormalizeChangeKey(raw[:i])
		if err != nil {
			continue
		}
		return lookupSluggedParentKey(ctx, exec, "change_cards", norm, strings.ToLower(raw[i+1:]))
	}
	return "", false, nil
}

func lookupMiscSlugAliasKey(ctx context.Context, exec dbconn.QueryExecutor, entityType, raw string) (string, bool, error) {
	table := canonicalParentTables[entityType]
	targetHyphens := 1
	if entityType == "tech_debt" {
		targetHyphens = 2
	}
	count := 0
	for i := 0; i < len(raw); i++ {
		if raw[i] != '-' {
			continue
		}
		count++
		if count != targetHyphens {
			continue
		}
		if i+1 >= len(raw) {
			return "", false, nil
		}
		prefix, slug := raw[:i], strings.ToLower(raw[i+1:])
		if !matchesCanonicalPrefix(entityType, prefix) {
			return "", false, nil
		}
		return lookupSluggedParentKey(ctx, exec, table, prefix, slug)
	}
	return "", false, nil
}

func matchesCanonicalPrefix(entityType, prefix string) bool {
	switch entityType {
	case "bug":
		return keys.IsBugKey(prefix)
	case "question":
		return keys.IsQuestionKey(prefix)
	case "sprint":
		return keys.IsSprintKey(prefix)
	case "tech_debt":
		return keys.IsTechDebtKey(prefix)
	default:
		return false
	}
}
