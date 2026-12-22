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
	var canonical string
	var found bool
	var err error
	if entityType == "change" {
		canonical, found, err = lookupChangeParentKey(ctx, exec, raw)
	} else {
		canonical, found, err = lookupNonChangeParentKey(ctx, exec, entityType, table, entityKey, raw)
	}
	if err != nil {
		if isMissingParentTableError(err, table) {
			return raw, false, nil
		}
		return "", false, fmt.Errorf("resolve canonical %s key %q: %w", entityType, entityKey, err)
	}
	if found {
		return canonical, true, nil
	}
	return raw, false, nil
}

func lookupNonChangeParentKey(ctx context.Context, exec dbconn.QueryExecutor, entityType, table, origKey, raw string) (string, bool, error) {
	canonical, found, err := lookupExactParentKey(ctx, exec, table, raw)
	if err != nil || found {
		return canonical, found, err
	}
	return lookupAliasParentKey(ctx, exec, entityType, origKey, raw)
}

func isMissingParentTableError(err error, table string) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	t := strings.ToLower(table)
	return strings.Contains(msg, "no such table: "+t) || strings.Contains(msg, "no such table: main."+t)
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

func splitAtNthHyphen(s string, n int) (prefix, rest string, ok bool) {
	if n <= 0 {
		return "", "", false
	}
	count := 0
	for i := 0; i < len(s); i++ {
		if s[i] != '-' {
			continue
		}
		count++
		if count == n {
			if i == 0 || i+1 >= len(s) {
				return "", "", false
			}
			return s[:i], s[i+1:], true
		}
	}
	return "", "", false
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isPrefixedDigits(s, prefix string) bool {
	return strings.HasPrefix(s, prefix) && isAllDigits(s[len(prefix):])
}

func isTaskTriplet(parts []string) bool {
	return len(parts) >= 3 && isPrefixedDigits(parts[0], "E") && isPrefixedDigits(parts[1], "F") && isAllDigits(parts[2])
}

func parseTaskAliasParts(raw string) (canonical, lowerSlug string, ok bool) {
	parts := strings.Split(raw, "-")
	if len(parts) == 3 && isTaskTriplet(parts) {
		return "T-" + raw, "", true
	}
	if len(parts) >= 5 && parts[0] == "T" && isTaskTriplet(parts[1:]) {
		slug := strings.Join(parts[4:], "-")
		return strings.Join(parts[:4], "-"), strings.ToLower(slug), slug != ""
	}
	if len(parts) >= 4 && isTaskTriplet(parts) {
		slug := strings.Join(parts[3:], "-")
		return "T-" + strings.Join(parts[:3], "-"), strings.ToLower(slug), slug != ""
	}
	return "", "", false
}

func lookupTaskAliasKey(ctx context.Context, exec dbconn.QueryExecutor, raw string) (string, bool, error) {
	canonical, lowerSlug, ok := parseTaskAliasParts(raw)
	if !ok {
		return "", false, nil
	}
	if lowerSlug == "" {
		return lookupExactParentKey(ctx, exec, "tasks", canonical)
	}
	return lookupSluggedParentKey(ctx, exec, "tasks", canonical, lowerSlug)
}

func lookupEpicAliasKey(ctx context.Context, exec dbconn.QueryExecutor, raw string) (string, bool, error) {
	prefix, slug, ok := splitAtNthHyphen(raw, 1)
	if !ok || !isPrefixedDigits(prefix, "E") {
		return "", false, nil
	}
	return lookupSluggedParentKey(ctx, exec, "epics", prefix, strings.ToLower(slug))
}

func isQualifiedFeaturePrefix(parts []string) bool {
	return len(parts) >= 3 && isPrefixedDigits(parts[0], "E") && isPrefixedDigits(parts[1], "F")
}

func lookupFeatureAliasKey(ctx context.Context, exec dbconn.QueryExecutor, origKey, raw string) (string, bool, error) {
	parts := strings.Split(raw, "-")
	if isQualifiedFeaturePrefix(parts) {
		return lookupQualifiedFeatureAlias(ctx, exec, parts)
	}
	if !isPrefixedDigits(parts[0], "F") {
		return "", false, nil
	}
	if len(parts) == 1 {
		return lookupUniqueFeatureShorthand(ctx, exec, origKey, "%-"+parts[0], "")
	}
	rest := strings.Join(parts[1:], "-")
	if rest == "" {
		return "", false, nil
	}
	return lookupUniqueFeatureShorthand(ctx, exec, origKey, "%-"+parts[0], strings.ToLower(rest))
}

func lookupQualifiedFeatureAlias(ctx context.Context, exec dbconn.QueryExecutor, parts []string) (string, bool, error) {
	featureKey := parts[0] + "-" + parts[1]
	rest := strings.Join(parts[2:], "-")
	if rest == "" {
		return "", false, nil
	}
	// Match FeatureRepository.getBySluggedKeyWithExec: purely numeric suffix
	// on a qualified E##-F##-<digits> key resolves to the parent feature.
	if isAllDigits(rest) {
		return lookupExactParentKey(ctx, exec, "features", featureKey)
	}
	return lookupSluggedParentKey(ctx, exec, "features", featureKey, strings.ToLower(rest))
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

// lookupChangeParentKey mirrors ChangeCardRepository.getByKeyWithExec:
// canonical normalized keys (e.g. CC-001) take precedence over literal legacy
// keys (e.g. CC-1) before falling back to literal or slugged lookup (R5-F4).
func lookupChangeParentKey(ctx context.Context, exec dbconn.QueryExecutor, raw string) (string, bool, error) {
	if norm, err := keys.NormalizeChangeKey(raw); err == nil {
		if canonical, found, lookupErr := lookupExactParentKey(ctx, exec, "change_cards", norm); lookupErr != nil || found {
			return canonical, found, lookupErr
		}
		if norm != raw {
			return lookupExactParentKey(ctx, exec, "change_cards", raw)
		}
		return "", false, nil
	}
	if canonical, found, err := lookupExactParentKey(ctx, exec, "change_cards", raw); err != nil || found {
		return canonical, found, err
	}
	return lookupChangeSlugFallback(ctx, exec, raw)
}

func lookupChangeSlugFallback(ctx context.Context, exec dbconn.QueryExecutor, raw string) (string, bool, error) {
	for i := 1; i < len(raw); i++ {
		if raw[i] != '-' || i+1 >= len(raw) {
			continue
		}
		norm, err := keys.NormalizeChangeKey(raw[:i])
		if err != nil {
			continue
		}
		slug := strings.ToLower(raw[i+1:])
		if canonical, found, lookupErr := lookupSluggedParentKey(ctx, exec, "change_cards", norm, slug); lookupErr != nil || found {
			return canonical, found, lookupErr
		}
		if raw[:i] != norm {
			return lookupSluggedParentKey(ctx, exec, "change_cards", raw[:i], slug)
		}
		return "", false, nil
	}
	return "", false, nil
}

func lookupChangeAliasKey(ctx context.Context, exec dbconn.QueryExecutor, raw string) (string, bool, error) {
	return lookupChangeParentKey(ctx, exec, raw)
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
		return isPrefixedDigits(prefix, "TD-")
	default:
		return false
	}
}
