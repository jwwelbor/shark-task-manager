package commands

import (
	"context"
	"errors"
	"testing"

	"github.com/jwwelbor/shark-task-manager/internal/models"
	"github.com/jwwelbor/shark-task-manager/internal/services"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// b091Resolver is a recording fake of the parking resume resolver.
type b091Resolver struct {
	target string
	err    error
	infos  []*services.NextStatusInfo
}

func (r *b091Resolver) DefaultAdvanceTarget(_ context.Context, info *services.NextStatusInfo) (string, error) {
	r.infos = append(r.infos, info)
	return r.target, r.err
}

// b091Parked makes "parked" the only parking status and installs the resolver.
// It also returns the entity types the parking lookup was asked about.
func b091Parked(t *testing.T, resolver *b091Resolver) *[]string {
	t.Helper()
	lookup, factory := isParkingStatus, newAdvanceTargetResolver
	t.Cleanup(func() { isParkingStatus, newAdvanceTargetResolver = lookup, factory })
	levels := &[]string{}
	isParkingStatus = func(entityType, status string) bool {
		*levels = append(*levels, entityType)
		return status == "parked"
	}
	newAdvanceTargetResolver = func() advanceTargetResolver { return resolver }
	return levels
}

// The helper must not construct the resolver for a non-parking status.
func TestB091Resolve_A4_NonParkingBuildsNoResolver(t *testing.T) {
	b091Parked(t, nil)
	newAdvanceTargetResolver = func() advanceTargetResolver {
		t.Fatal("resolver constructed for a non-parking status")
		return nil
	}
	target, err := resolveDefaultAdvanceTarget(context.Background(), "task", b091Info(b091TaskKey, "alpha", "bravo", "charlie"))
	require.NoError(t, err)
	assert.Equal(t, "bravo", target)
}

// A2: the helper reports unusable info as an error instead of panicking.
func TestB091Resolve_A2_UnusableInfoIsAnError(t *testing.T) {
	cases := map[string]struct {
		info *services.NextStatusInfo
		want string
	}{
		"nil_info":       {nil, "no next-status info"},
		"no_transitions": {b091Info(b091TaskKey, "alpha"), `no transitions available from status "alpha"`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			b091Parked(t, nil)
			var target string
			var err error
			require.NotPanics(t, func() { target, err = resolveDefaultAdvanceTarget(context.Background(), "task", tc.info) })
			require.EqualError(t, err, tc.want)
			assert.Empty(t, target)
		})
	}
}

func TestB091Advance_A6_ParkedUsesResolvedTarget(t *testing.T) {
	resolver := &b091Resolver{target: "charlie"}
	levels := b091Parked(t, resolver)
	svc := &b091Service{info: b091Info(b091TaskKey, "parked", "bravo", "charlie")}
	b091Advance(t, svc)
	_, err := b091RunAdvance(t, map[string]string{"agent": "dev"})
	require.NoError(t, err)
	assert.Equal(t, []string{"task"}, *levels)
	assert.Equal(t, []*services.NextStatusInfo{svc.info}, resolver.infos)
	assert.Equal(t, []b091Call{{Key: b091TaskKey, Target: "charlie", Opts: services.TransitionOptions{
		Agent: "dev", Outcome: "charlie",
	}}}, svc.calls)
}

func TestB091Advance_A6_ResolverErrorWritesNothing(t *testing.T) {
	cause := errors.New("unresolved")
	b091Parked(t, &b091Resolver{err: cause})
	svc := &b091Service{info: b091Info(b091TaskKey, "parked", "bravo")}
	b091Advance(t, svc)
	_, err := b091RunAdvance(t, nil)
	require.ErrorIs(t, err, cause)
	assert.Empty(t, svc.calls)
}

// The resolver runs before the Question gate: its error wins over a block.
func TestB091Advance_A6_QuestionBlockOrder(t *testing.T) {
	unresolved := errors.New("unresolved")
	for name, resolver := range map[string]*b091Resolver{
		"unusable_history": {err: unresolved},
		"resolved":         {target: "bravo"},
	} {
		t.Run(name, func(t *testing.T) {
			b091Parked(t, resolver)
			svc := &b091Service{info: b091Info(b091TaskKey, "parked", "bravo")}
			b091Advance(t, svc)
			advanceQuestionBlocker = func() questionBlockChecker {
				return questionBlockerFunc(func(context.Context, models.EntityType, string) (*services.QuestionBlock, error) {
					return &services.QuestionBlock{QuestionKey: "Q001"}, nil
				})
			}
			_, err := b091RunAdvance(t, nil)
			var blocked *services.QuestionBlockedError
			if resolver.err != nil {
				require.ErrorIs(t, err, unresolved)
				assert.False(t, errors.As(err, &blocked))
			} else {
				require.ErrorAs(t, err, &blocked)
			}
			assert.Len(t, resolver.infos, 1)
			assert.Empty(t, svc.calls)
		})
	}
}

// A --workdir rejection wins over the resolver, which is not called.
func TestB091Advance_A6_WorkdirRejectionPrecedesResolver(t *testing.T) {
	resolver := &b091Resolver{err: errors.New("unresolved")}
	b091Parked(t, resolver)
	svc := &b091Service{info: b091Info("B001", "parked", "bravo")}
	b091Advance(t, svc)
	cmd := b091Command(t, addStatusAdvanceFlags, map[string]string{"workdir": t.TempDir()})
	_, err := b091Output(t, false, func() error { return runStatusAdvance(cmd, []string{"B001"}) })
	require.EqualError(t, err, "--workdir is only supported when advancing bug research")
	assert.Empty(t, resolver.infos)
	assert.Empty(t, svc.calls)
}

func TestB091Advance_A7_OutcomeSkipsResolver(t *testing.T) {
	resolver := &b091Resolver{target: "bravo"}
	b091Parked(t, resolver)
	svc := &b091Service{info: b091Info(b091TaskKey, "parked", "bravo")}
	b091Advance(t, svc)
	_, err := b091RunAdvance(t, map[string]string{"outcome": "pass"})
	require.EqualError(t, err, `unknown outcome "pass"`)
	assert.Empty(t, resolver.infos)
	assert.Empty(t, svc.calls)
}

// b091NextCommands runs the generic and task next-status commands.
var b091NextCommands = []struct {
	name, level string
	run         func(t *testing.T, jsonMode bool, svc *b091Service, flags map[string]string) (string, error)
}{
	{"generic", "epic", func(t *testing.T, jsonMode bool, svc *b091Service, flags map[string]string) (string, error) {
		args := []string{"E16"}
		for name, value := range flags {
			args = append(args, "--"+name+"="+value)
		}
		return b091RunNext(t, jsonMode, svc, args...)
	}},
	{"task", "task", b091RunTaskNext},
}

func TestB091Next_A8_AutomaticPathUsesResolver(t *testing.T) {
	for _, command := range b091NextCommands {
		t.Run(command.name, func(t *testing.T) {
			resolver := &b091Resolver{target: "charlie"}
			levels := b091Parked(t, resolver)
			svc := &b091Service{info: b091Info(b091TaskKey, "parked", "bravo", "charlie")}
			out, err := command.run(t, false, svc, nil)
			require.NoError(t, err)
			assert.Contains(t, out, "Auto-selected next status: charlie (from 2 options)")
			assert.Equal(t, []string{command.level}, *levels)
			require.Len(t, svc.calls, 1)
			assert.Equal(t, "charlie", svc.calls[0].Target)
		})
	}
}

func TestB091Next_A8_ResolverErrorStopsTransition(t *testing.T) {
	for _, command := range b091NextCommands {
		t.Run(command.name, func(t *testing.T) {
			cause := errors.New("unresolved")
			b091Parked(t, &b091Resolver{err: cause})
			svc := &b091Service{info: b091Info(b091TaskKey, "parked", "bravo")}
			out, err := command.run(t, false, svc, nil)
			require.ErrorIs(t, err, cause)
			assert.NotContains(t, out, "Auto-selected")
			assert.Empty(t, svc.calls)
		})
	}
}

func TestB091Next_A8_ExplicitPathsSkipResolver(t *testing.T) {
	cases := []struct {
		name     string
		jsonMode bool
		flags    map[string]string
	}{
		{"status", false, map[string]string{"status": "bravo"}},
		{"preview", false, map[string]string{"preview": "true"}},
		{"json", true, nil},
	}
	for _, command := range b091NextCommands {
		for _, tc := range cases {
			t.Run(command.name+"_"+tc.name, func(t *testing.T) {
				resolver := &b091Resolver{err: errors.New("unresolved")}
				b091Parked(t, resolver)
				svc := &b091Service{info: b091Info(b091TaskKey, "parked", "bravo")}
				_, err := command.run(t, tc.jsonMode, svc, tc.flags)
				require.NoError(t, err)
				assert.Empty(t, resolver.infos)
			})
		}
	}
}
