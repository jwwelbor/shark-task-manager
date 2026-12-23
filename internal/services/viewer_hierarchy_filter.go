// Package services provides the business logic layer for the shark task manager.
package services

import (
	"context"

	"github.com/jwwelbor/shark-task-manager/internal/models"
)

// computeHierarchyTagIDSets calls EntityIDsByTags for each entity type in the hierarchy
// using the AND operator. Returns *UnregisteredTagError unchanged on invalid tag names.
// (REQ-F-010, AC-T4, TC-AC07-3)
func (s *ViewerService) computeHierarchyTagIDSets(ctx context.Context, tags []string) (map[models.EntityType]map[int64]struct{}, error) {
	entityTypes := []models.EntityType{
		models.EntityTypeEpic,
		models.EntityTypeFeature,
		models.EntityTypeTask,
		models.EntityTypeQuestion,
		models.EntityTypeBug,
		models.EntityTypeChange,
		models.EntityTypeTechDebt,
		models.EntityTypeIdea,
	}
	result := make(map[models.EntityType]map[int64]struct{}, len(entityTypes))
	for _, et := range entityTypes {
		ids, err := s.tagSvc.EntityIDsByTags(ctx, et, tags, TagQueryOpAnd)
		if err != nil {
			return nil, err // propagate *UnregisteredTagError unchanged
		}
		set := make(map[int64]struct{}, len(ids))
		for _, id := range ids {
			set[id] = struct{}{}
		}
		result[et] = set
	}
	return result, nil
}

// fetchTagsForHierarchy collects entity IDs from the result tree (using the unexported
// dbID field on FlatEntity) and issues at most one batched AttachedTagNamesByIDs call
// one per entity type present in the response. Non-present types are skipped.
// Returns a nested map[EntityType]map[ID][]string for O(1) per-entity lookup.
// (REQ-F-004, AC-16, ADR-F06-1)
func (s *ViewerService) fetchTagsForHierarchy(ctx context.Context, resp *HierarchyResponse) map[models.EntityType]map[int64][]string {
	result := make(map[models.EntityType]map[int64][]string)

	fetch := func(et models.EntityType, ids []int64) {
		if len(ids) == 0 {
			return
		}
		m, err := s.tagSvc.AttachedTagNamesByIDs(ctx, et, ids)
		if err != nil {
			return // best-effort: decoration errors don't fail the endpoint
		}
		result[et] = m
	}

	// Hierarchical entities — IDs come from embedded model pointers.
	// B017 / E27-F02 REQ-F-002: hierarchy no longer carries task data, so task
	// tags are not decorated here; they are fetched alongside task rows by the
	// lazy /features/{key}/tasks endpoint.
	epicIDs := make([]int64, 0, len(resp.Epics))
	var featureIDs []int64
	for _, e := range resp.Epics {
		epicIDs = append(epicIDs, e.Epic.ID)
		for _, f := range e.Features {
			featureIDs = append(featureIDs, f.Feature.ID)
		}
	}
	fetch(models.EntityTypeEpic, epicIDs)
	fetch(models.EntityTypeFeature, featureIDs)

	// Flat entities — IDs come from the unexported dbID field set during construction.
	fetch(models.EntityTypeQuestion, flatEntityIDs(resp.Questions))
	fetch(models.EntityTypeBug, flatEntityIDs(resp.Bugs))
	fetch(models.EntityTypeChange, flatEntityIDs(resp.ChangeCards))
	fetch(models.EntityTypeTechDebt, flatEntityIDs(resp.TechDebts))
	fetch(models.EntityTypeIdea, flatEntityIDs(resp.Ideas))

	return result
}

func flatEntityIDs(items []*FlatEntity) []int64 {
	ids := make([]int64, 0, len(items))
	for _, item := range items {
		if item.dbID != 0 {
			ids = append(ids, item.dbID)
		}
	}
	return ids
}

// applyTagsToHierarchy walks the result tree and assigns Tags to every DTO
// from the tagsByEntity lookup map. Always assigns []string{} when no tags
// are present (never nil) — ADR-F06-2.
func applyTagsToHierarchy(resp *HierarchyResponse, tagsByEntity map[models.EntityType]map[int64][]string) {
	applyTagsToEpicsAndFeatures(resp.Epics, tagsByEntity[models.EntityTypeEpic], tagsByEntity[models.EntityTypeFeature])
	applyTagsToFlatSlice(resp.Questions, tagsByEntity[models.EntityTypeQuestion])
	applyTagsToFlatSlice(resp.Bugs, tagsByEntity[models.EntityTypeBug])
	applyTagsToFlatSlice(resp.ChangeCards, tagsByEntity[models.EntityTypeChange])
	applyTagsToFlatSlice(resp.TechDebts, tagsByEntity[models.EntityTypeTechDebt])
	applyTagsToFlatSlice(resp.Ideas, tagsByEntity[models.EntityTypeIdea])
}

func applyTagsToEpicsAndFeatures(epics []*HierarchyEpic, epicMap, featureMap map[int64][]string) {
	for _, e := range epics {
		if tags, ok := epicMap[e.Epic.ID]; ok {
			e.Tags = tags
		}
		if e.Tags == nil {
			e.Tags = []string{}
		}
		for _, f := range e.Features {
			if tags, ok := featureMap[f.Feature.ID]; ok {
				f.Tags = tags
			}
			if f.Tags == nil {
				f.Tags = []string{}
			}
		}
	}
}

func applyTagsToFlatSlice(items []*FlatEntity, tagMap map[int64][]string) {
	for _, item := range items {
		if item.dbID != 0 {
			if tags, ok := tagMap[item.dbID]; ok {
				item.Tags = tags
			}
		}
		if item.Tags == nil {
			item.Tags = []string{}
		}
	}
}

// pruneHierarchy removes from resp all entities that are not in idSets.
// Epics are pruned if they have no directly matching tag AND no surviving features.
// Features are pruned if they have no directly matching tag AND no task in the
// feature matches the tag filter. Flat entities are independently filtered using
// their unexported dbID.
//
// B017 / E27-F02 REQ-F-002: since tasks are no longer embedded in the hierarchy,
// task-level prune decisions are surfaced via the precomputed
// featuresWithTaggedTasks set (mapping task-tag matches back to parent
// features). Task task_count/blocked_count are NOT recomputed from the filter
// — they remain the unfiltered counts for the feature, and the lazy
// /features/{key}/tasks endpoint applies the same tag filter when fetching
// task rows.
// (ADR-F06-4, REQ-F-010, TC-AC06-1 through TC-AC06-5)
func pruneHierarchy(resp *HierarchyResponse, idSets map[models.EntityType]map[int64]struct{}, featuresWithTaggedTasks map[int64]struct{}) {
	resp.Epics = pruneEpicsAndFeatures(resp.Epics, idSets[models.EntityTypeEpic], idSets[models.EntityTypeFeature], featuresWithTaggedTasks)
	resp.Questions = pruneFlatSlice(resp.Questions, idSets[models.EntityTypeQuestion])
	resp.Bugs = pruneFlatSlice(resp.Bugs, idSets[models.EntityTypeBug])
	resp.ChangeCards = pruneFlatSlice(resp.ChangeCards, idSets[models.EntityTypeChange])
	resp.TechDebts = pruneFlatSlice(resp.TechDebts, idSets[models.EntityTypeTechDebt])
	resp.Ideas = pruneFlatSlice(resp.Ideas, idSets[models.EntityTypeIdea])
}

func pruneEpicsAndFeatures(epics []*HierarchyEpic, epicMatchIDs, featureMatchIDs, featuresWithTaggedTasks map[int64]struct{}) []*HierarchyEpic {
	prunedEpics := make([]*HierarchyEpic, 0, len(epics))
	for _, e := range epics {
		prunedFeatures := make([]*HierarchyFeature, 0, len(e.Features))
		for _, f := range e.Features {
			_, featureDirectly := featureMatchIDs[f.Feature.ID]
			_, hasMatchingTask := featuresWithTaggedTasks[f.Feature.ID]
			if featureDirectly || hasMatchingTask {
				prunedFeatures = append(prunedFeatures, f)
			}
		}
		_, epicDirectly := epicMatchIDs[e.Epic.ID]
		if epicDirectly || len(prunedFeatures) > 0 {
			e.Features = prunedFeatures
			prunedEpics = append(prunedEpics, e)
		}
	}
	return prunedEpics
}

func pruneFlatSlice(items []*FlatEntity, matchIDs map[int64]struct{}) []*FlatEntity {
	if items == nil {
		return nil
	}
	pruned := make([]*FlatEntity, 0, len(items))
	for _, item := range items {
		if item.dbID == 0 {
			pruned = append(pruned, item)
			continue
		}
		if _, ok := matchIDs[item.dbID]; ok {
			pruned = append(pruned, item)
		}
	}
	return pruned
}
