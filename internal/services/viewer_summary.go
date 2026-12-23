// Package services provides the business logic layer for the shark task manager.
package services

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/workflow"
)

// Summary returns entity-type counts with per-status color/phase metadata
// from the workflow service.
func (s *ViewerService) Summary(ctx context.Context) (*SummaryResponse, error) {
	epicCounts, err := s.epicRepo.CountByStatus(ctx)
	if err != nil {
		return nil, fmt.Errorf("viewer summary: failed to count epics: %w", err)
	}
	featureCounts, err := s.featureRepo.CountByStatus(ctx)
	if err != nil {
		return nil, fmt.Errorf("viewer summary: failed to count features: %w", err)
	}
	taskCounts, err := s.taskRepo.CountByStatus(ctx)
	if err != nil {
		return nil, fmt.Errorf("viewer summary: failed to count tasks: %w", err)
	}
	blockedCount, err := s.taskRepo.CountBlocked(ctx)
	if err != nil {
		return nil, fmt.Errorf("viewer summary: failed to count blocked tasks: %w", err)
	}
	bugCounts, bugSeverity, err := s.summarizeBugs(ctx)
	if err != nil {
		return nil, err
	}
	ccCounts, err := s.changeCardRepo.CountByStatus(ctx)
	if err != nil {
		return nil, fmt.Errorf("viewer summary: failed to count change cards by status: %w", err)
	}
	techDebtCounts, err := s.summarizeTechDebts(ctx)
	if err != nil {
		return nil, err
	}
	ideaCounts, err := s.summarizeIdeas(ctx)
	if err != nil {
		return nil, err
	}

	return &SummaryResponse{
		Epics:    enrichEntityCounts(epicCounts, s.workflowSvc.ForLevel(workflow.LevelEpic)),
		Features: enrichEntityCounts(featureCounts, s.workflowSvc.ForLevel(workflow.LevelFeature)),
		Tasks: SummaryTaskCounts{
			SummaryEntityCounts: enrichEntityCounts(taskCounts, s.workflowSvc.ForLevel(workflow.LevelTask)),
			BlockedCount:        blockedCount,
		},
		Bugs: SummaryBugCounts{
			SummaryEntityCounts: enrichEntityCounts(bugCounts, s.workflowSvc.ForLevel(workflow.LevelBug)),
			BySeverity:          bugSeverity,
		},
		ChangeCards: enrichEntityCounts(ccCounts, s.workflowSvc.ForLevel(workflow.LevelChange)),
		TechDebts:   techDebtCounts,
		Ideas:       ideaCounts,
	}, nil
}

func (s *ViewerService) summarizeBugs(ctx context.Context) (map[string]int, map[string]int, error) {
	bugCounts, err := s.bugRepo.CountByStatus(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("viewer summary: failed to count bugs by status: %w", err)
	}
	bugSeverity, err := s.bugRepo.CountBySeverity(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("viewer summary: failed to count bugs by severity: %w", err)
	}
	return bugCounts, bugSeverity, nil
}

func (s *ViewerService) summarizeTechDebts(ctx context.Context) (*SummaryEntityCounts, error) {
	if s.techDebtRepo == nil {
		return nil, nil
	}
	techDebtCounts, err := s.techDebtRepo.CountByStatus(ctx)
	if err != nil {
		return nil, fmt.Errorf("viewer summary: failed to count tech debts by status: %w", err)
	}
	counts := enrichEntityCounts(techDebtCounts, s.workflowSvc.ForLevel(workflow.LevelTechDebt))
	return &counts, nil
}

func (s *ViewerService) summarizeIdeas(ctx context.Context) (*SummaryEntityCounts, error) {
	if s.ideaRepo == nil {
		return nil, nil
	}
	ideas, err := s.ideaRepo.ListAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("viewer summary: failed to list ideas: %w", err)
	}
	raw := make(map[string]int, len(ideas))
	for _, i := range ideas {
		raw[string(i.Status)]++
	}
	ic := enrichIdeaCounts(raw)
	return &ic, nil
}

// enrichEntityCounts converts a raw status→count map into a SummaryEntityCounts
// with workflow-derived color, phase, and progress_weight fields.
func enrichEntityCounts(counts map[string]int, svc *workflow.Service) SummaryEntityCounts {
	result := SummaryEntityCounts{ByStatus: []StatusColorInfo{}}
	seen := make(map[string]bool, len(counts))
	for status := range counts {
		seen[status] = true
	}
	emit := func(st string, count int) {
		result.ByStatus = append(result.ByStatus, buildStatusColorInfo(st, count, svc))
		result.Total += count
	}
	for _, st := range svc.GetAllStatusesOrdered() {
		if c, ok := counts[st]; ok && c > 0 {
			emit(st, c)
			seen[st] = false
		}
	}
	for st, c := range counts {
		if seen[st] && c > 0 {
			emit(st, c)
		}
	}
	return result
}

func buildStatusColorInfo(st string, count int, svc *workflow.Service) StatusColorInfo {
	meta := svc.GetStatusMetadata(st)
	return StatusColorInfo{
		Status:         st,
		Count:          count,
		Color:          colorOrGray(meta.Color),
		Phase:          phaseOrUnknown(meta.Phase),
		ProgressWeight: getProgressWeight(svc, st),
	}
}

// ideaStatusOrder defines the display order for idea status buckets.
var ideaStatusOrder = []string{"new", "on_hold", "converted", "archived"}

// ideaStatusColors maps idea status names to display hex colors.
// Ideas are not workflow-driven, so colors are static.
var ideaStatusColors = map[string]string{
	"new":       "#60a5fa", // blue
	"on_hold":   "#fbbf24", // amber
	"converted": "#34d399", // green
	"archived":  "#6b7280", // gray
}

// enrichIdeaCounts converts a raw idea status→count map into a SummaryEntityCounts
// using static color assignments (ideas are not workflow-driven).
func enrichIdeaCounts(counts map[string]int) SummaryEntityCounts {
	result := SummaryEntityCounts{}
	seen := make(map[string]bool, len(counts))
	for st := range counts {
		seen[st] = true
	}

	for _, st := range ideaStatusOrder {
		if c, ok := counts[st]; ok && c > 0 {
			color := ideaStatusColors[st]
			if color == "" {
				color = "#6b7280"
			}
			result.ByStatus = append(result.ByStatus, StatusColorInfo{
				Status: st,
				Count:  c,
				Color:  color,
			})
			result.Total += c
			seen[st] = false
		}
	}
	// Any statuses not in the predefined order.
	for st, c := range counts {
		if seen[st] && c > 0 {
			result.ByStatus = append(result.ByStatus, StatusColorInfo{
				Status: st,
				Count:  c,
				Color:  "#6b7280",
			})
			result.Total += c
		}
	}
	if result.ByStatus == nil {
		result.ByStatus = []StatusColorInfo{}
	}
	return result
}

// getProgressWeight retrieves the ProgressWeight for a status from the underlying
// workflow config. Falls back to 0.0 for unknown statuses.
func getProgressWeight(svc *workflow.Service, statusName string) float64 {
	wf := svc.GetWorkflow()
	if wf == nil {
		return 0.0
	}
	meta, ok := wf.GetStatusMetadata(statusName)
	if !ok {
		return 0.0
	}
	return meta.ProgressWeight
}

// parseViewerRelationships parses the relationships_json string produced by the
// viewer_task_relationships SQL view into a []ViewerRelatedEntity. Returns a
// non-nil empty slice on parse error or when jsonStr is empty / "[]".
func parseViewerRelationships(jsonStr string) []ViewerRelatedEntity {
	if jsonStr == "" || jsonStr == "[]" {
		return []ViewerRelatedEntity{}
	}
	var raw []struct {
		Direction        string `json:"direction"`
		RelationshipType string `json:"relationship_type"`
		EntityType       string `json:"entity_type"`
		EntityKey        string `json:"entity_key"`
	}
	if err := json.Unmarshal([]byte(jsonStr), &raw); err != nil {
		fmt.Fprintf(os.Stderr, "viewer: failed to parse relationships JSON: %v\n", err)
		return []ViewerRelatedEntity{}
	}
	result := make([]ViewerRelatedEntity, 0, len(raw))
	for _, r := range raw {
		result = append(result, ViewerRelatedEntity{
			Direction:        r.Direction,
			RelationshipType: models.EntityRelationshipType(r.RelationshipType),
			EntityType:       models.EntityType(r.EntityType),
			EntityKey:        r.EntityKey,
		})
	}
	return result
}

// synthesizeIdeaContent looks up an idea by key and returns a synthesized
// markdown FileResponse built from the idea's stored fields (title, description,
// notes, status, priority). Ideas have no file_path in the database.
func (s *ViewerService) synthesizeIdeaContent(ctx context.Context, key string) (*FileResponse, error) {
	if s.ideaRepo == nil {
		return &FileResponse{Exists: false}, nil
	}
	idea, err := s.ideaRepo.GetByKey(ctx, key)
	if err != nil {
		return &FileResponse{Exists: false}, nil
	}
	return &FileResponse{
		Exists:  true,
		Content: synthesizeIdeaMarkdown(idea),
		Path:    "ideas/" + idea.Key,
	}, nil
}

// synthesizeIdeaMarkdown builds a markdown document from an idea's stored fields.
func synthesizeIdeaMarkdown(idea *models.Idea) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "# %s\n\n", idea.Title)
	fmt.Fprintf(&sb, "**Key**: `%s`  \n", idea.Key)
	fmt.Fprintf(&sb, "**Status**: %s  \n", idea.Status)
	if idea.Priority != nil {
		fmt.Fprintf(&sb, "**Priority**: %d  \n", *idea.Priority)
	}
	sb.WriteString("\n")
	if idea.Description != nil && *idea.Description != "" {
		sb.WriteString("## Description\n\n")
		sb.WriteString(*idea.Description)
		sb.WriteString("\n\n")
	}
	if idea.Notes != nil && *idea.Notes != "" {
		sb.WriteString("## Notes\n\n")
		sb.WriteString(*idea.Notes)
		sb.WriteString("\n")
	}
	return sb.String()
}
