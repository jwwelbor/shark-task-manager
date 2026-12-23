// Package services provides the business logic layer for the shark task manager.
package services

import (
	"context"
	"fmt"
	"log/slog"
	"sort"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	questionrepo "github.com/jwwelbor/shark-task-manager/internal/repository/question"
	"github.com/jwwelbor/shark-task-manager/internal/repository/task"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// Hierarchy returns epics ordered by execution_order ASC, created_at ASC,
// with features and task/blocked counts embedded.
//
// opts.Tags: when non-empty and tagSvc is wired, the response is pruned so that
// only entities with the AND-intersection of all provided tags survive
// (ADR-F06-4, REQ-F-010).  When tagSvc is nil, opts.Tags is silently ignored
// and every entity DTO carries Tags: []string{} (REQ-F-015, ADR-F06-2).
//
// Tag decoration (REQ-F-004): at most one call to tagSvc.AttachedTagNamesByIDs
// per entity type present (epic, feature, task, question, bug, change, tech debt,
// idea).
func (s *ViewerService) Hierarchy(ctx context.Context, opts HierarchyOptions) (*HierarchyResponse, error) {
	data, err := s.loadHierarchyData(ctx)
	if err != nil {
		return nil, err
	}
	idSets, err := s.loadHierarchyTagFilter(ctx, opts.Tags)
	if err != nil {
		return nil, err // propagate *UnregisteredTagError or repo error unchanged
	}
	result := s.buildHierarchyEpics(data)
	if err := s.populateHierarchyFlatSections(ctx, opts, data.techDebts, result); err != nil {
		return nil, err
	}
	if s.tagSvc != nil {
		applyTagsToHierarchy(result, s.fetchTagsForHierarchy(ctx, result))
	}
	if idSets != nil {
		featuresWithTaggedTasks, err := s.mapTaggedTasksToFeatures(ctx, idSets)
		if err != nil {
			return nil, err
		}
		pruneHierarchy(result, idSets, featuresWithTaggedTasks)
	}
	return result, nil
}

type hierarchyLoadData struct {
	epics               []*models.Epic
	featuresByEpic      map[int64][]*models.Feature
	taskCountsByFeature map[int64]task.FeatureTaskCounts
	techDebts           []*models.TechDebt
	docsByEpic          map[int64][]*HierarchyDoc
	docsByFeature       map[int64][]*HierarchyDoc
}

func (s *ViewerService) loadHierarchyData(ctx context.Context) (*hierarchyLoadData, error) {
	epics, err := s.epicRepo.List(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("viewer hierarchy: failed to list epics: %w", err)
	}
	allFeatures, err := s.featureRepo.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("viewer hierarchy: failed to list features: %w", err)
	}
	// B017 / E27-F02 REQ-F-002: hierarchy is lazy-load — only counts are returned per feature.
	taskCounts, err := s.taskRepo.CountsByFeature(ctx)
	if err != nil {
		return nil, fmt.Errorf("viewer hierarchy: failed to count tasks by feature: %w", err)
	}
	techDebts, err := s.listSortedTechDebts(ctx)
	if err != nil {
		return nil, err
	}
	sort.Slice(epics, func(i, j int) bool { return epics[i].Key < epics[j].Key })
	featuresByEpic := make(map[int64][]*models.Feature, len(allFeatures))
	for _, f := range allFeatures {
		featuresByEpic[f.EpicID] = append(featuresByEpic[f.EpicID], f)
	}
	docsByEpic, docsByFeature := s.loadHierarchyDocs(ctx)
	return &hierarchyLoadData{
		epics: epics, featuresByEpic: featuresByEpic, taskCountsByFeature: taskCounts,
		techDebts: techDebts, docsByEpic: docsByEpic, docsByFeature: docsByFeature,
	}, nil
}

func (s *ViewerService) listSortedTechDebts(ctx context.Context) ([]*models.TechDebt, error) {
	if s.techDebtRepo == nil {
		return nil, nil
	}
	techDebts, err := s.techDebtRepo.ListAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("viewer hierarchy: failed to list tech debts: %w", err)
	}
	sort.SliceStable(techDebts, func(i, j int) bool {
		if !techDebts[i].CreatedAt.Equal(techDebts[j].CreatedAt) {
			return techDebts[i].CreatedAt.After(techDebts[j].CreatedAt)
		}
		if !techDebts[i].UpdatedAt.Equal(techDebts[j].UpdatedAt) {
			return techDebts[i].UpdatedAt.After(techDebts[j].UpdatedAt)
		}
		return techDebts[i].Key < techDebts[j].Key
	})
	return techDebts, nil
}

func (s *ViewerService) loadHierarchyDocs(ctx context.Context) (map[int64][]*HierarchyDoc, map[int64][]*HierarchyDoc) {
	docsByEpic := make(map[int64][]*HierarchyDoc)
	docsByFeature := make(map[int64][]*HierarchyDoc)
	if s.entityDocRepo == nil {
		return docsByEpic, docsByFeature
	}
	bulkDocs, err := s.entityDocRepo.ListAll(ctx)
	if err != nil {
		// Best-effort doc decoration: keep hierarchy usable if doc query fails.
		slog.Warn("viewer.hierarchy: failed to list entity docs", "error", err)
		return docsByEpic, docsByFeature
	}
	for _, d := range bulkDocs {
		hd := &HierarchyDoc{Title: d.Title, Path: d.FilePath}
		switch d.EntityType {
		case "epic":
			docsByEpic[d.EntityID] = append(docsByEpic[d.EntityID], hd)
		case "feature":
			docsByFeature[d.EntityID] = append(docsByFeature[d.EntityID], hd)
		}
	}
	return docsByEpic, docsByFeature
}

func (s *ViewerService) loadHierarchyTagFilter(ctx context.Context, tags []string) (map[models.EntityType]map[int64]struct{}, error) {
	if len(tags) == 0 || s.tagSvc == nil {
		return nil, nil
	}
	return s.computeHierarchyTagIDSets(ctx, tags)
}

func (s *ViewerService) buildHierarchyEpics(data *hierarchyLoadData) *HierarchyResponse {
	epicSvc := s.workflowSvc.ForLevel(workflow.LevelEpic)
	featureSvc := s.workflowSvc.ForLevel(workflow.LevelFeature)
	result := &HierarchyResponse{
		ProjectName: projectNameFromRoot(s.projectRoot),
		Epics:       make([]*HierarchyEpic, 0, len(data.epics)),
	}
	for _, epic := range data.epics {
		epicMeta := epicSvc.GetStatusMetadata(string(epic.Status))
		docs := data.docsByEpic[epic.ID]
		if docs == nil {
			docs = []*HierarchyDoc{}
		}
		he := &HierarchyEpic{
			Epic: epic, Features: []*HierarchyFeature{},
			StatusColor: colorOrGray(epicMeta.Color), StatusPhase: phaseOrUnknown(epicMeta.Phase),
			Docs: docs, Tags: []string{}, // ADR-F06-2: always non-nil
		}
		features := data.featuresByEpic[epic.ID]
		sortHierarchyFeatures(features)
		for _, f := range features {
			he.Features = append(he.Features, buildHierarchyFeature(f, featureSvc, data))
		}
		result.Epics = append(result.Epics, he)
	}
	return result
}

func sortHierarchyFeatures(features []*models.Feature) {
	sort.Slice(features, func(i, j int) bool {
		oi, oj := maxInt, maxInt
		if features[i].ExecutionOrder != nil {
			oi = *features[i].ExecutionOrder
		}
		if features[j].ExecutionOrder != nil {
			oj = *features[j].ExecutionOrder
		}
		if oi != oj {
			return oi < oj
		}
		return features[i].CreatedAt.Before(features[j].CreatedAt)
	})
}

func buildHierarchyFeature(f *models.Feature, featureSvc *workflow.Service, data *hierarchyLoadData) *HierarchyFeature {
	counts := data.taskCountsByFeature[f.ID]
	fDocs := data.docsByFeature[f.ID]
	if fDocs == nil {
		fDocs = []*HierarchyDoc{}
	}
	fMeta := featureSvc.GetStatusMetadata(string(f.Status))
	return &HierarchyFeature{
		Feature: f, TaskCount: counts.Total, BlockedCount: counts.Blocked,
		StatusColor: colorOrGray(fMeta.Color), StatusPhase: phaseOrUnknown(fMeta.Phase),
		Docs: fDocs, Tags: []string{}, // ADR-F06-2: always non-nil
	}
}

func (s *ViewerService) populateHierarchyFlatSections(ctx context.Context, opts HierarchyOptions, techDebts []*models.TechDebt, result *HierarchyResponse) error {
	if s.questionRepo != nil {
		questions, err := s.listHierarchyQuestions(ctx)
		if err != nil {
			return fmt.Errorf("viewer hierarchy: failed to list questions: %w", err)
		}
		qSvc := s.workflowSvc.ForLevel(workflow.LevelQuestion)
		result.Questions = make([]*FlatEntity, 0, len(questions))
		for _, q := range questions {
			result.Questions = append(result.Questions, newFlatEntity(q.ID, q.Key, q.Title, string(q.Status), colorOrGray(qSvc.GetStatusMetadata(string(q.Status)).Color), q.Size))
		}
	}
	s.populateHierarchyBugsAndChanges(ctx, opts.IncludeTerminal, result)
	if len(techDebts) > 0 {
		tdSvc := s.workflowSvc.ForLevel(workflow.LevelTechDebt)
		result.TechDebts = make([]*FlatEntity, 0, len(techDebts))
		for _, td := range techDebts {
			result.TechDebts = append(result.TechDebts, newFlatEntity(td.ID, td.Key, td.Title, string(td.Status), colorOrGray(tdSvc.GetStatusMetadata(string(td.Status)).Color), td.Size))
		}
	}
	s.populateHierarchyIdeas(ctx, result)
	return nil
}

func (s *ViewerService) populateHierarchyBugsAndChanges(ctx context.Context, includeTerminal bool, result *HierarchyResponse) {
	if s.bugListRepo != nil {
		bugs, err := s.bugListRepo.ListAll(ctx, includeTerminal)
		if err != nil {
			// Best-effort optional flat section.
			slog.Warn("viewer.hierarchy: failed to list bugs", "error", err)
		} else {
			bugSvc := s.workflowSvc.ForLevel(workflow.LevelBug)
			result.Bugs = make([]*FlatEntity, 0, len(bugs))
			for _, b := range bugs {
				result.Bugs = append(result.Bugs, newFlatEntity(b.ID, b.Key, b.Title, string(b.Status), colorOrGray(bugSvc.GetStatusMetadata(string(b.Status)).Color), b.Size))
			}
		}
	}
	if s.changeCardListRepo != nil {
		ccs, err := s.changeCardListRepo.ListAll(ctx, includeTerminal)
		if err != nil {
			// Best-effort optional flat section.
			slog.Warn("viewer.hierarchy: failed to list change cards", "error", err)
		} else {
			ccSvc := s.workflowSvc.ForLevel(workflow.LevelChange)
			result.ChangeCards = make([]*FlatEntity, 0, len(ccs))
			for _, cc := range ccs {
				result.ChangeCards = append(result.ChangeCards, newFlatEntity(cc.ID, cc.Key, cc.Title, string(cc.Status), colorOrGray(ccSvc.GetStatusMetadata(string(cc.Status)).Color), cc.Size))
			}
		}
	}
}

func (s *ViewerService) populateHierarchyIdeas(ctx context.Context, result *HierarchyResponse) {
	if s.ideaRepo == nil {
		return
	}
	allIdeas, err := s.ideaRepo.ListAll(ctx)
	if err != nil {
		// Best-effort optional flat section.
		slog.Warn("viewer.hierarchy: failed to list ideas", "error", err)
		return
	}
	result.Ideas = make([]*FlatEntity, 0, len(allIdeas))
	for _, idea := range allIdeas {
		color, ok := ideaStatusColors[string(idea.Status)]
		if !ok {
			color = "#6b7280"
		}
		result.Ideas = append(result.Ideas, newFlatEntity(idea.ID, idea.Key, idea.Title, string(idea.Status), color, idea.Size))
	}
}

// newFlatEntity initializes Tags to []string{} (never nil) per ADR-F06-2 and preserves unexported dbID for tag decoration and pruning.
func newFlatEntity(id int64, key, title, status, color string, size *int) *FlatEntity {
	return &FlatEntity{Key: key, Title: title, Status: status, StatusColor: color, Tags: []string{}, Size: size, dbID: id}
}

func (s *ViewerService) mapTaggedTasksToFeatures(ctx context.Context, idSets map[models.EntityType]map[int64]struct{}) (map[int64]struct{}, error) {
	taskMatchSet, ok := idSets[models.EntityTypeTask]
	if !ok || len(taskMatchSet) == 0 {
		return map[int64]struct{}{}, nil
	}
	// B017 / E27-F02 REQ-F-002: map task-tag matches back to parent feature IDs for pruning.
	matchedTaskIDs := make([]int64, 0, len(taskMatchSet))
	for id := range taskMatchSet {
		matchedTaskIDs = append(matchedTaskIDs, id)
	}
	featureIDs, err := s.taskRepo.FeatureIDsForTaskIDs(ctx, matchedTaskIDs)
	if err != nil {
		return nil, fmt.Errorf("viewer hierarchy: map tagged tasks to features: %w", err)
	}
	return featureIDs, nil
}

// listHierarchyQuestions reads the finite Q001-Q999 namespace in repository
// pages. The hierarchy is the existing generic Viewer entity source, not a
// focused Question query route; it supplies only the FlatEntity projection.
func (s *ViewerService) listHierarchyQuestions(ctx context.Context) ([]*models.Question, error) {
	const pageSize = 100
	questions := make([]*models.Question, 0)
	for offset := 0; ; offset += pageSize {
		page, err := s.questionRepo.List(ctx, questionrepo.QuestionListFilter{Limit: pageSize, Offset: offset})
		if err != nil {
			return nil, err
		}
		questions = append(questions, page...)
		if len(page) < pageSize {
			return questions, nil
		}
	}
}

// colorOrGray returns the color if non-empty, otherwise "gray".
func colorOrGray(color string) string {
	if color == "" {
		return "gray"
	}
	return color
}

// phaseOrUnknown returns the phase if non-empty, otherwise "unknown".
func phaseOrUnknown(phase string) string {
	if phase == "" {
		return "unknown"
	}
	return phase
}
