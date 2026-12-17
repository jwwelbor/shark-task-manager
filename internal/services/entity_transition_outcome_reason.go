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
func (s *EntityService) synthesizeOutcomeReason(t *transition, features TransitionFeatures, backward bool) {
	key := t.opts.SynthesizeBackwardReason
	if !features.DetectBackward || key == "" || t.opts.Force || t.opts.Reason != "" {
		return
	}
	if !backward {
		return
	}
	t.opts.Reason = fmt.Sprintf("release outcome: %s", key)
	if sink, ok := t.repo.(transitionReasonSink); ok {
		sink.SetTransitionReason(t.opts.Reason)
	}
}

// resolveTransitionDirection shares one direction result between synthesis and enforcement.
func (s *EntityService) resolveTransitionDirection(t *transition, features TransitionFeatures) error {
	if !features.DetectBackward {
		return nil
	}
	backward, err := s.workflowSvc.IsBackwardTransition(t.source, t.target)
	if err != nil {
		if !t.opts.Force {
			return fmt.Errorf("could not determine transition direction: %w", err)
		}
		backward = false
	}
	s.synthesizeOutcomeReason(t, features, backward)
	t.isBackward, err = s.enforceBackwardReason(t.source, t.target, t.opts.Force, t.opts.Reason, backward)
	return err
}

// SetTransitionReason records the effective reason chosen by the shared flow
// so guarded and unguarded task writes persist it in task history and notes.
func (a *taskEntityRepoAdapter) SetTransitionReason(reason string) {
	if a.opts == nil || reason == "" {
		return
	}
	if a.opts.suppressRejection {
		a.opts.notes = &reason
		return
	}
	a.opts.reason = &reason
}
