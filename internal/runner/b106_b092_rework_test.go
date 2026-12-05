package runner

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestB106_B092_ReworkUsesDecodedReplyNotTransportMetadata(t *testing.T) {
	for _, tc := range []struct {
		name    string
		replies []string
		want    int
	}{
		{name: "same reply with changing envelope", replies: []string{"same", "same"}, want: 2},
		{name: "changed reply allows another attempt", replies: []string{"first", "second", "second"}, want: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newReworkRig(t, "task", "development")
			rig.sameCandidate()
			rig.reply = func(_ string, visit int) string {
				return tc.replies[min(visit-1, len(tc.replies)-1)] + "\nRECOMMENDED OUTCOME: fail"
			}
			dispatcher := &MockDispatcher{DispatchFunc: func(ctx context.Context, input DispatchInput) (*DispatchResult, error) {
				result, err := rig.dispatch(ctx, input)
				if err != nil {
					return nil, err
				}
				reply := result.Stdout
				result.WorkerReply = &reply
				result.Stdout = fmt.Sprintf(`{"type":"result","session_id":%d}`, len(rig.dispatched))
				return result, nil
			}}
			for _, provider := range []string{"", "anthropic", "openai"} {
				rig.ctrl.dispatchers[provider] = dispatcher
			}
			result := rig.run()
			require.Equal(t, "paused", result.Outcome, "error: %s", result.Error)
			require.Len(t, rig.dispatched, tc.want)
		})
	}
}
