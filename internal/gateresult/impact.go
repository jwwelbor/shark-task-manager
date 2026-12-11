package gateresult

import "fmt"

// AffectedArtifact is one artifact invalidated by a change, within an I-04
// ChangeImpactSet.
type AffectedArtifact struct {
	Path            string `json:"path"`
	ArtifactKind    string `json:"artifact_kind"`
	InvalidatedText string `json:"invalidated_text"`
	Disposition     string `json:"disposition"`
	FollowUpKey     string `json:"follow_up_key,omitempty"`
}

// AffectedConsumer is one production caller accounted for by an I-04
// ChangeImpactSet.
type AffectedConsumer struct {
	EntityKey             string   `json:"entity_key"`
	ProductionCallerPath  string   `json:"production_caller_path"`
	AffectedIDs           []string `json:"affected_ids,omitempty"`
	RegressionTestPointer string   `json:"regression_test_pointer"`
}

// SharedName is one owned name and its checked producer/consumer usages,
// within an I-04 ChangeImpactSet.
type SharedName struct {
	Name   string   `json:"name"`
	Usages []string `json:"usages,omitempty"`
}

// ChangeImpactSet is the I-04 ChangeImpactSet v1 payload.
type ChangeImpactSet struct {
	SourceKind        string             `json:"source_kind"`
	SourceKey         string             `json:"source_key"`
	SourcePointer     string             `json:"source_pointer"`
	ChangeSummary     string             `json:"change_summary"`
	AffectedArtifacts []AffectedArtifact `json:"affected_artifacts,omitempty"`
	AffectedConsumers []AffectedConsumer `json:"affected_consumers,omitempty"`
	SharedNames       []SharedName       `json:"shared_names,omitempty"`
	Verification      []string           `json:"verification,omitempty"`
	Status            string             `json:"status"`
}

// ValidateChangeImpactSet validates a standalone I-04 ChangeImpactSet v1
// payload outside of a GateResult (REQ-F-006's `shark impact record` ADR
// adoption boundary). It reuses the exact same field-level bounds and
// required-shape checks GateResult.Validate applies to each entry of its
// change_impacts collection; standalone callers get one validation error
// class, not a second parser.
func ValidateChangeImpactSet(c ChangeImpactSet) error {
	return c.validate(0)
}

func (c ChangeImpactSet) validate(index int) error {
	prefix := fmt.Sprintf("change_impacts[%d]", index)
	// source_kind's literal token set (question/tech_debt/change_card/adr/...)
	// is not yet fixed by any canonical spec text; only bounded-text shape is
	// checked here rather than inventing enum tokens ahead of that decision.
	if err := boundedFields(prefix,
		textField{"source_kind", c.SourceKind, IdentityMaxBytes},
		textField{"source_key", c.SourceKey, IdentityMaxBytes},
		textField{"source_pointer", c.SourcePointer, PointerMaxBytes},
		textField{"change_summary", c.ChangeSummary, SummaryMaxBytes}); err != nil {
		return err
	}
	if err := c.validateAffected(prefix); err != nil {
		return err
	}
	if err := boundedList(prefix+".verification", c.Verification, PointerMaxBytes); err != nil {
		return err
	}
	if c.Status != "accounted" && c.Status != "incomplete" {
		return newValidationError(prefix+".status", ErrorClassSchema, "must be accounted or incomplete")
	}
	return nil
}

func (c ChangeImpactSet) validateAffected(prefix string) error {
	if err := boundedItems(prefix+".affected_artifacts", c.AffectedArtifacts,
		func(i int, a AffectedArtifact) error { return a.validate(prefix, i) }); err != nil {
		return err
	}
	if err := boundedItems(prefix+".affected_consumers", c.AffectedConsumers,
		func(i int, a AffectedConsumer) error { return a.validate(prefix, i) }); err != nil {
		return err
	}
	return boundedItems(prefix+".shared_names", c.SharedNames,
		func(i int, sn SharedName) error { return sn.validate(prefix, i) })
}

func (a AffectedArtifact) validate(prefix string, index int) error {
	p := fmt.Sprintf("%s.affected_artifacts[%d]", prefix, index)
	if err := boundedFields(p,
		textField{"path", a.Path, PointerMaxBytes},
		textField{"artifact_kind", a.ArtifactKind, IdentityMaxBytes},
		textField{"invalidated_text", a.InvalidatedText, SummaryMaxBytes},
		textField{"disposition", a.Disposition, IdentityMaxBytes}); err != nil {
		return err
	}
	return optionalText(p+".follow_up_key", a.FollowUpKey, IdentityMaxBytes)
}

func (a AffectedConsumer) validate(prefix string, index int) error {
	p := fmt.Sprintf("%s.affected_consumers[%d]", prefix, index)
	if err := boundedFields(p,
		textField{"entity_key", a.EntityKey, IdentityMaxBytes},
		textField{"production_caller_path", a.ProductionCallerPath, PointerMaxBytes}); err != nil {
		return err
	}
	if err := boundedList(p+".affected_ids", a.AffectedIDs, IdentityMaxBytes); err != nil {
		return err
	}
	return boundedText(p+".regression_test_pointer", a.RegressionTestPointer, 1, PointerMaxBytes)
}

func (sn SharedName) validate(prefix string, index int) error {
	p := fmt.Sprintf("%s.shared_names[%d]", prefix, index)
	if err := boundedText(p+".name", sn.Name, 1, IdentityMaxBytes); err != nil {
		return err
	}
	return boundedList(p+".usages", sn.Usages, PointerMaxBytes)
}
