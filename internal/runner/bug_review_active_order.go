package runner

import "fmt"

// order is a previously proven position in the parent-authored event stream.
type orderedActiveReviewEvent struct {
	order       int64
	run, digest string
	event       activeReviewEvent
}

func foldOrderedActiveReviewEvents(events []orderedActiveReviewEvent) (*activeReviewFindings, error) {
	state := newActiveReviewFindings()
	seen := make(map[string]bool)
	var previous int64
	for _, item := range events {
		if item.order <= previous || item.run == "" || item.digest == "" {
			return nil, fmt.Errorf("review event order or identity is unverified")
		}
		previous = item.order
		key := item.run + "/" + item.digest
		if seen[key] {
			continue
		}
		seen[key] = true
		if item.event.review {
			state.latest, state.latestAt = item.event.seed, item.event.position
			state.latestRun, state.latestOp = item.run, item.digest
		}
		if err := state.observe(item.event); err != nil {
			return nil, err
		}
	}
	return state, nil
}
