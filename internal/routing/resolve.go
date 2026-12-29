package routing

import (
	"fmt"
	"strings"

	"github.com/jwwelbor/shark-task-manager/internal/entitytype"
	"github.com/jwwelbor/shark-task-manager/internal/modelclass"
)

// Source records which precedence tier produced a routing decision (REQ-F-009).
type Source string

// Decision source tokens.
const (
	SourceFlag         Source = "flag"
	SourceConfigStep   Source = "config_step"
	SourceWorkflowStep Source = "workflow_step"
)

// ListOrigin records whether a class list came from shipped defaults or project config.
type ListOrigin string

// Candidate list origin tokens.
const (
	ListOriginShipped ListOrigin = "shipped"
	ListOriginProject ListOrigin = "project"
)

// SkipReasonMissingCLI is recorded when a candidate fails local preflight.
const SkipReasonMissingCLI = "missing_cli"

// SkippedRoute records a candidate excluded during route resolution.
type SkippedRoute struct {
	Route  Route  `json:"route"`
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
}

// Input supplies all pure inputs to Resolve (spec §2.4.4).
type Input struct {
	EntityType        string
	Step              string
	StepClass         string
	StepProvider      string
	StepModel         string
	Effort            string
	IndependentOf     []string
	Authors           []Author
	Config            *Config
	Override          string
	AllowSameModel    string
	AllowSameModelSet bool
	Usable            func(Route, string) error
}

// Decision is the deterministic output of Resolve (REQ-F-009, REQ-F-010, REQ-F-025).
type Decision struct {
	Class          string         `json:"class,omitempty"`
	Source         Source         `json:"source"`
	ListOrigin     ListOrigin     `json:"list_origin,omitempty"`
	Candidates     []Route        `json:"candidates"`
	Chosen         Route          `json:"chosen"`
	Fallbacks      []Route        `json:"fallbacks,omitempty"`
	Skipped        []SkippedRoute `json:"skipped,omitempty"`
	Independence   string         `json:"independence,omitempty"`
	Notice         string         `json:"notice,omitempty"`
	Block          *RouteBlock    `json:"route_block,omitempty"`
	OverrideReason string         `json:"override_reason,omitempty"`
	AllUnavailable bool           `json:"all_unavailable,omitempty"`
}

// Resolve deterministically resolves the route for a workflow step (REQ-F-009, REQ-F-025).
// Precedence: Override (--route) > Config.Steps[<entity>.<step>] > workflow step.
// Independence filtering runs before availability filtering.
func Resolve(in Input) (Decision, error) {
	if err := validateStepInput(in); err != nil {
		return Decision{}, err
	}
	dec, err := selectCandidates(in)
	if err != nil {
		return Decision{}, err
	}
	surviving := FilterIndependence(&dec, in)
	if dec.Block != nil {
		return dec, nil
	}
	applyUsability(&dec, surviving, in.Effort, in.Usable)
	finalizeChosenIndependence(&dec, in)
	return dec, nil
}

func validateStepInput(in Input) error {
	if in.AllowSameModel != "" || in.AllowSameModelSet {
		if strings.TrimSpace(in.Override) == "" {
			return fmt.Errorf("--allow-same-model requires --route")
		}
		if err := ValidateOverrideReason(in.AllowSameModel); err != nil {
			return err
		}
	}
	if in.StepClass == "" {
		return nil
	}
	if !modelclass.IsValid(in.StepClass) {
		return fmt.Errorf("unknown step class %q", in.StepClass)
	}
	if strings.TrimSpace(in.StepProvider) != "" || strings.TrimSpace(in.StepModel) != "" {
		return fmt.Errorf("step %q cannot set class %q together with provider or model", in.Step, in.StepClass)
	}
	return nil
}

func finalizeChosenIndependence(dec *Decision, in Input) {
	if len(in.IndependentOf) == 0 || dec.Independence != IndependenceVerified {
		return
	}
	if NormalizeFamily(dec.Chosen.Model) == "" {
		dec.Independence = IndependenceUnverifiedUnknown
		if dec.Notice == "" {
			dec.Notice = NoticeUnverifiedUnknownModel
		}
	}
}

func selectCandidates(in Input) (Decision, error) {
	if in.Override != "" {
		target, err := ParseTarget(in.Override)
		if err != nil {
			return Decision{}, err
		}
		return expandTarget(target, SourceFlag, in.Config), nil
	}
	if target, ok := lookupStepTarget(in.Config, in.EntityType, in.Step); ok {
		return expandTarget(target, SourceConfigStep, in.Config), nil
	}
	return expandWorkflowStep(in)
}

func lookupStepTarget(cfg *Config, entityType, step string) (Target, bool) {
	if cfg == nil || len(cfg.Steps) == 0 || step == "" {
		return Target{}, false
	}
	level, ok := entitytype.NormalizeWorkflowLevel(entityType)
	if !ok {
		return Target{}, false
	}
	target, exists := cfg.Steps[level+"."+step]
	return target, exists
}

func expandTarget(target Target, source Source, cfg *Config) Decision {
	if target.IsClass() {
		candidates, origin := expandClass(target.Class, cfg)
		return Decision{
			Class:      target.Class,
			Source:     source,
			ListOrigin: origin,
			Candidates: candidates,
		}
	}
	return Decision{
		Source:     source,
		Candidates: []Route{target.Route},
	}
}

func expandWorkflowStep(in Input) (Decision, error) {
	if in.StepClass != "" {
		return expandTarget(Target{Class: in.StepClass}, SourceWorkflowStep, in.Config), nil
	}
	launcher, err := LauncherFromProvider(in.StepProvider)
	if err != nil {
		return Decision{}, err
	}
	model := strings.TrimSpace(in.StepModel)
	if model != "" {
		if _, err := ParseRoute(launcher + ":" + model); err != nil {
			return Decision{}, err
		}
	}
	return Decision{
		Source:     SourceWorkflowStep,
		Candidates: []Route{{Launcher: launcher, Model: model}},
	}, nil
}

func expandClass(class string, cfg *Config) ([]Route, ListOrigin) {
	if cfg != nil {
		if projectRoutes := cfg.Classes[class]; len(projectRoutes) > 0 {
			cp := make([]Route, len(projectRoutes))
			copy(cp, projectRoutes)
			return cp, ListOriginProject
		}
	}
	return ShippedClassRoutes(class), ListOriginShipped
}

func applyUsability(dec *Decision, candidates []Route, effort string, usableFn func(Route, string) error) {
	if len(candidates) == 0 {
		return
	}
	if usableFn == nil {
		dec.Chosen = candidates[0]
		if len(candidates) > 1 {
			dec.Fallbacks = append([]Route(nil), candidates[1:]...)
		}
		return
	}

	usable := make([]Route, 0, len(candidates))
	for _, cand := range candidates {
		if err := usableFn(cand, effort); err != nil {
			dec.Skipped = append(dec.Skipped, SkippedRoute{
				Route:  cand,
				Reason: SkipReasonMissingCLI,
				Detail: err.Error(),
			})
			continue
		}
		usable = append(usable, cand)
	}

	if len(usable) == 0 {
		dec.Chosen = candidates[0]
		dec.AllUnavailable = true
		if dec.Notice == "" {
			dec.Notice = SkipReasonMissingCLI
		}
		return
	}
	dec.Chosen = usable[0]
	if len(usable) > 1 {
		dec.Fallbacks = usable[1:]
	}
}
