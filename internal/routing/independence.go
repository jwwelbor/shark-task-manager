package routing

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// Independence skip, block, status, and notice tokens (REQ-F-025, REQ-F-026, R-2026-12-28-03).
const (
	SkipReasonSameFamily          = "same_family"
	BlockReasonNoIndependentRoute = "no_independent_route"

	IndependenceNotRequired           = "not_required"
	IndependenceVerified              = "verified"
	IndependenceUnverifiedSingleRoute = "unverified_single_route"
	IndependenceUnverifiedUnknown     = "unverified_unknown_model"
	IndependenceOverridden            = "overridden"

	NoticeUnverifiedSingleRoute  = "independence unverified (single-route config)"
	NoticeUnverifiedUnknownModel = "independence unverified (unknown model)"

	MaxOverrideReasonBytes = 500
)

// RouteBlock describes a strict routing block that must pause execution before
// claim or dispatch (REQ-F-019, REQ-F-025).
type RouteBlock struct {
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

// ValidateOverrideReason validates a `--allow-same-model` reason string:
// 1..500 bytes of valid UTF-8 with no embedded NUL bytes (REQ-F-026, TC-18).
// The reason is never trimmed so callers persist it byte-exact.
func ValidateOverrideReason(reason string) error {
	if len(reason) == 0 || len(reason) > MaxOverrideReasonBytes {
		return fmt.Errorf("--allow-same-model reason must be 1..%d bytes, got %d", MaxOverrideReasonBytes, len(reason))
	}
	if !utf8.ValidString(reason) {
		return fmt.Errorf("--allow-same-model reason must be valid UTF-8")
	}
	if strings.IndexByte(reason, 0) >= 0 {
		return fmt.Errorf("--allow-same-model reason must not contain NUL bytes")
	}
	return nil
}

// FilterIndependence applies the Phase 2 §1.4 independence decision table to
// dec before availability filtering (REQ-F-025). It updates dec's
// Independence, Skipped, Notice, Block, and OverrideReason fields and returns
// the surviving candidate routes eligible for availability filtering.
func FilterIndependence(dec *Decision, in Input) []Route {
	if len(in.IndependentOf) == 0 {
		dec.Independence = IndependenceNotRequired
		return dec.Candidates
	}

	knownFamilies, hasUnknown := classifyAuthorFamilies(in.Authors)
	if !isStrictIndependence(*dec) {
		return filterSingleShippedRoute(dec, knownFamilies, hasUnknown)
	}
	return filterStrictRoutes(dec, in, knownFamilies, hasUnknown)
}

func isStrictIndependence(dec Decision) bool {
	return len(dec.Candidates) >= 2 ||
		dec.Source == SourceFlag ||
		dec.Source == SourceConfigStep ||
		dec.ListOrigin == ListOriginProject
}

func classifyAuthorFamilies(authors []Author) (map[string]bool, bool) {
	if len(authors) == 0 {
		return nil, true
	}
	known := make(map[string]bool)
	hasUnknown := false
	for _, a := range authors {
		fam := a.Family()
		if fam == "" {
			hasUnknown = true
			continue
		}
		known[fam] = true
	}
	return known, hasUnknown
}

func filterSingleShippedRoute(dec *Decision, knownFamilies map[string]bool, hasUnknown bool) []Route {
	if hasUnknown {
		dec.Independence = IndependenceUnverifiedUnknown
		dec.Notice = NoticeUnverifiedUnknownModel
		return dec.Candidates
	}
	candFamily := NormalizeFamily(dec.Candidates[0].Model)
	if candFamily == "" {
		dec.Independence = IndependenceUnverifiedUnknown
		dec.Notice = NoticeUnverifiedUnknownModel
		return dec.Candidates
	}
	if knownFamilies[candFamily] {
		dec.Independence = IndependenceUnverifiedSingleRoute
		dec.Notice = NoticeUnverifiedSingleRoute
		return dec.Candidates
	}
	dec.Independence = IndependenceVerified
	return dec.Candidates
}

func filterStrictRoutes(dec *Decision, in Input, knownFamilies map[string]bool, hasUnknown bool) []Route {
	surviving, dropped, matched := partitionByAuthorFamily(dec.Candidates, knownFamilies)
	if len(surviving) > 0 {
		dec.Skipped = append(dec.Skipped, dropped...)
		if hasUnknown {
			dec.Independence = IndependenceUnverifiedUnknown
			dec.Notice = NoticeUnverifiedUnknownModel
		} else {
			dec.Independence = IndependenceVerified
		}
		return surviving
	}
	if dec.Source == SourceFlag && (in.AllowSameModel != "" || in.AllowSameModelSet) {
		dec.Independence = IndependenceOverridden
		dec.OverrideReason = in.AllowSameModel
		return dec.Candidates
	}
	dec.Skipped = append(dec.Skipped, dropped...)
	dec.Block = &RouteBlock{
		Reason: BlockReasonNoIndependentRoute,
		Detail: formatIndependenceBlockDetail(dropped, matched),
	}
	return nil
}

func partitionByAuthorFamily(candidates []Route, knownFamilies map[string]bool) ([]Route, []SkippedRoute, map[string]bool) {
	surviving := make([]Route, 0, len(candidates))
	var dropped []SkippedRoute
	matched := make(map[string]bool)
	for _, cand := range candidates {
		fam := NormalizeFamily(cand.Model)
		if fam != "" && knownFamilies[fam] {
			matched[fam] = true
			dropped = append(dropped, SkippedRoute{
				Route:  cand,
				Reason: SkipReasonSameFamily,
				Detail: fmt.Sprintf("matches author model family %s", fam),
			})
			continue
		}
		surviving = append(surviving, cand)
	}
	return surviving, dropped, matched
}

func formatIndependenceBlockDetail(dropped []SkippedRoute, matched map[string]bool) string {
	routes := make([]string, len(dropped))
	for i, s := range dropped {
		routes[i] = s.Route.String()
	}
	families := make([]string, 0, len(matched))
	for fam := range matched {
		families = append(families, fam)
	}
	sort.Strings(families)
	return fmt.Sprintf(
		"all candidate routes (%s) match author model family (%s); pass --route <launcher>:<model> --allow-same-model \"<reason>\" to override",
		strings.Join(routes, ", "),
		strings.Join(families, ", "),
	)
}
