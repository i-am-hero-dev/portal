package runnercli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// The host's log keeps three events and closes a reader that falls behind: nothing takes
// from the spool, as during a refusal, and every event is still there, in order.
func TestSpool_NothingIsLostWhileNothingIsSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := agent.NewEventLog(3, 0)
		in, err := log.Follow(t.Context(), 0)
		require.NoError(t, err)
		out := spool(t.Context(), in, spoolMost)
		for range 20 {
			log.Append(agent.Event{Kind: agent.EventText})
			synctest.Wait()
		}
		for want := range int64(20) {
			require.Equal(t, want+1, (<-out).Seq)
		}
	})
}

// A rule added while the judge's verdict waits for the hub stands above it. When the rules
// cannot be read again, a person decides.
func TestApprovalRelay_ADenyAddedDuringTheWaitWins(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		later []string
		code  int
		want  []agent.Decision
		cards bool
	}{
		"a deny rule":      {[]string{"deny Bash"}, http.StatusOK, []agent.Decision{{Message: "Denied by a project rule"}}, false},
		"rules are unread": {nil, http.StatusInternalServerError, nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			refused, cards := false, 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var q proto.ApprovalExchange
				if json.NewDecoder(r.Body).Decode(&q) != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				out := proto.ApprovalReply{Judge: &proto.JudgeTask{Title: "Fix", Folder: "/work"}}
				switch {
				case q.Op == proto.ApprovalJudge && !refused:
					refused = true
					w.Header().Set("Retry-After", "1")
					w.WriteHeader(http.StatusTooManyRequests)
					return
				case q.Op == proto.ApprovalJudge:
					t.Error("the verdict is recorded after the rules of now")
				case q.Op == proto.ApprovalRules && refused:
					out = proto.ApprovalReply{Rules: c.later}
					w.WriteHeader(c.code)
				case q.Op == proto.ApprovalSync && len(q.Pending) > 0:
					cards++
				}
				_ = json.NewEncoder(w).Encode(out)
			}))
			t.Cleanup(srv.Close)
			pool := &keeperPool{hub: NewClient(srv.URL, "token"), log: zap.NewNop(), judge: &judge{Ask: func(context.Context, string, string, string) (string, error) {
				return `{"decision":"allow","reason":"a build"}`, nil
			}}}
			s, relay := &answeredSession{}, &approvalRelay{codex: true}
			relay.learn(&agent.Event{})
			relay.observe(&agent.Event{Kind: agent.EventApproval, Approval: &agent.Approval{ID: "req-1"}})
			ctx, run := proto.WithLeaseEpoch(t.Context(), 1), bson.NewObjectID().Hex()
			require.Eventually(t, func() bool {
				if err := relay.sync(ctx, pool, s, run, "session", 1); err != nil {
					t.Error(err)
				}
				return len(s.got) > 0 || cards > 0
			}, pollQuiet+10*time.Second, 10*time.Millisecond)
			require.Equal(t, c.want, s.got)
			require.Equal(t, c.cards, cards > 0)
		})
	}
}
