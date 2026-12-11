package runner

import "fmt"

type reviewInspectionIndex struct {
	fresh   map[string]bool
	carried map[string]bool
}

func allAnglesInspected(indexes map[*bugPredecessor]map[string]reviewInspectionIndex, pred *bugPredecessor, path string) bool {
	for _, angle := range []string{"a", "b", "c", "d", "e", "f"} {
		if indexedDirectInspection(indexes, pred, angle, bugCarriedUnit{Path: reviewGitPath(path)}) != nil {
			return false
		}
	}
	return true
}

// indexedDirectInspection indexes each verified predecessor angle once per
// comparison. The index is owned by that comparison and is never persisted.
func indexedDirectInspection(indexes map[*bugPredecessor]map[string]reviewInspectionIndex, pred *bugPredecessor, name string, unit bugCarriedUnit) error {
	angle, found := pred.angles[name]
	if !found || !angle.CandidateIdentity.matches(pred.scope) {
		return fmt.Errorf("predecessor angle %s is unavailable", name)
	}
	if indexes[pred] == nil {
		indexes[pred] = make(map[string]reviewInspectionIndex)
	}
	index, exists := indexes[pred][name]
	if !exists {
		index = reviewInspectionIndex{fresh: pathSet(angle.ReviewedFiles), carried: make(map[string]bool, len(angle.CarriedUnits))}
		for _, carried := range angle.CarriedUnits {
			index.carried[string(carried.Path)] = true
		}
		indexes[pred][name] = index
	}
	if index.carried[string(unit.Path)] {
		return fmt.Errorf("recursive credit is not allowed")
	}
	for _, path := range append([]string{string(unit.Path)}, unit.Inputs...) {
		if !index.fresh[path] {
			return fmt.Errorf("predecessor angle %s has no direct inspection of %q", name, path)
		}
	}
	return nil
}
