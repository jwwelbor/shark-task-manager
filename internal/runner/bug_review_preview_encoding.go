package runner

import (
	"encoding/json"
	"fmt"
	"slices"
	"unicode/utf8"
)

// MarshalJSON is the single encoding point for every preview serialization.
// encoding/json replaces invalid UTF-8 with U+FFFD, which would merge distinct
// Git paths, so a preview holding such a path is rejected instead.
func (p ReviewPreview) MarshalJSON() ([]byte, error) {
	for _, path := range p.encodedPaths() {
		if !utf8.ValidString(path) {
			return nil, fmt.Errorf("preview path %s is not valid UTF-8", quoteReviewGitPath(path))
		}
	}
	if p.SuccessorOnlyPaths == nil {
		p.SuccessorOnlyPaths = []string{}
	}
	type fields ReviewPreview
	return json.Marshal(fields(p))
}

// encodedPaths lists every Git or file path the preview serializes.
func (p ReviewPreview) encodedPaths() []string {
	var paths []string
	for _, unit := range p.Units {
		paths = append(paths, unit.Path)
	}
	for _, units := range p.CarryUnits {
		for _, unit := range units {
			paths = append(append(paths, string(unit.Path)), unit.Inputs...)
		}
	}
	paths = append(paths, p.SuccessorOnlyPaths...)
	return append(paths, p.Assignments.encodedPaths()...)
}

func (a *reviewAssignments) encodedPaths() []string {
	if a == nil {
		return nil
	}
	var paths []string
	for _, angle := range a.Angles {
		paths = append(paths, slices.Concat(angle.FreshPaths, angle.DeltaPaths, angle.SuccessorOnlyPaths, angle.BaseContext, angle.DeltaContext)...)
		paths = append(paths, angle.BaseDiffPath, angle.DeltaDiffPath)
	}
	return paths
}
