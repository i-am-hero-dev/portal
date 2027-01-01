package mcpserver_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/pkg/utc"
)

// The answer comes as a message: a session that gets none is told so at once.
func TestRequestWork_ASessionThatNoMessageReaches(t *testing.T) {
	now := utc.Now()
	old := now.Add(-20 * time.Minute)
	for name, tc := range map[string]struct {
		session model.Session
		want    string
	}{
		"open":              {session: model.Session{LastEventAt: now, ChannelSeenAt: &now}},
		"never served":      {session: model.Session{LastEventAt: now}, want: "messages do not reach session s1 (nothing brings them"},
		"not served now":    {session: model.Session{LastEventAt: old, ChannelSeenAt: &old}, want: "messages do not reach session s1 (nothing brings them"},
		"closed":            {session: model.Session{LastEventAt: utc.Now(), Closed: true}, want: "is closed"},
		"known to be out":   {session: model.Session{LastEventAt: utc.Now(), DeliveryProblem: "no-socket"}, want: "messages do not reach session s1 (no-socket)"},
		"it was out before": {session: model.Session{LastEventAt: old, ChannelSeenAt: &now, DeliveryProblem: "no-socket"}, want: "messages do not reach session s1 (nothing brings them"},
	} {
		o := ownRig(t)
		tc.session.SessionID = "s1"
		o.cfg.Sessions = mcpserver.SessionsOf(t, []model.SessionRow{{Session: tc.session}})
		s := mcpserver.Bare(&o.cfg)
		err := mcpserver.RefuseUnreached(s, mcpserver.CtxOf("tok#7-100-5"), "s1")
		if tc.want == "" {
			require.NoError(t, err, name)
			continue
		}
		require.ErrorContains(t, err, tc.want, name)
		require.ErrorContains(t, err, "nothing was queued", name)
	}
}
