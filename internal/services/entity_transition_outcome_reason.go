package services

import "fmt"

// transitionReasonSink is implemented by an EntityRepository whose durable
// writers captured the caller's reason before the shared flow ran (the task
// adapter). The shared flow hands it the effective reason so every writer and
// history records the same one.
type transitionReasonSink interface {
	SetTransitionReason(reason string)
}

// synthesizeOutcomeReason supplies "release outcome: <key>" as the reason of
// an unforced backward transition that has none and whose caller named an
// explicit worker outcome. Direction uses the transition's own normalized
// source and target; a direction error is left to the backward check.
func (s *EntityService) synthesizeOutcomeReason(t *transition, features TransitionFeatures) {
	key := t.opts.SynthesizeBackwardReason
	if !features.DetectBackward || key == "" || t.opts.Force || t.opts.Reason != "" {
		return
	}
	if backward, err := s.workflowSvc.IsBackwardTransition(t.source, t.target); err != nil || !backward {
		return
	}
	t.opts.Reason = fmt.Sprintf("release outcome: %s", key)
	if sink, ok := t.repo.(transitionReasonSink); ok {
		sink.SetTransitionReason(t.opts.Reason)
	}
}

// SetTransitionReason records the effective reason chosen by the shared flow
// so guarded and unguarded task writes persist it in task history and notes.
func (a *taskEntityRepoAdapter) SetTransitionReason(reason string) {
	if a.opts != nil && reason != "" {
		a.opts.reason = &reason
	}
}
