package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func dialUnix(t *testing.T, socket string) net.Conn {
	t.Helper()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "unix", socket)
	require.NoError(t, err)
	return conn
}

// A Codex session has no sandbox of ours: its requests go to the judge, and the
// owner hears only of those the judge leaves to them.
func TestApprovalRelay_AsksTheJudge(t *testing.T) {
	for name, tc := range map[string]struct {
		answer string
		err    error
		want   []agent.Decision
		reason string // on the owner's card
		fails  bool   // the hub does not record it
	}{
		"allowed":      {answer: `{"decision":"allow","reason":"a build"}`, want: []agent.Decision{{Allow: true}}},
		"denied":       {answer: `{"decision":"deny","reason":"leaves the folder"}`, want: []agent.Decision{{Message: deniedByJudge("leaves the folder")}}},
		"left":         {answer: `{"decision":"ask","reason":"unclear"}`, reason: "claude-sonnet-5-6 · unclear"},
		"no answer":    {err: errors.New("no network"), reason: "claude-sonnet-5-6 · the judge did not answer"},
		"not recorded": {answer: `{"decision":"allow","reason":"a build"}`, fails: true, reason: "its decision could not be recorded"},
	} {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var cards, judgements []proto.ApprovalExchange
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var q proto.ApprovalExchange
				if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
					t.Error(err)
				}
				mu.Lock()
				defer mu.Unlock()
				var out proto.ApprovalReply
				switch q.Op {
				case proto.ApprovalRules:
					out.Judge = &proto.JudgeTask{Title: "Fix", Folder: "/work"}
				case proto.ApprovalJudge:
					if tc.fails {
						http.Error(w, "away", http.StatusBadGateway)
						return
					}
					judgements = append(judgements, q)
				case proto.ApprovalSync:
					if len(q.Pending) > 0 {
						cards = append(cards, q)
					}
				}
				if err := json.NewEncoder(w).Encode(out); err != nil {
					t.Error(err)
				}
			}))
			defer srv.Close()
			release := make(chan struct{})
			pool := &keeperPool{hub: NewClient(srv.URL, "token"), log: zap.NewNop(), judge: &judge{Ask: func(context.Context, string, string, string) (string, error) {
				<-release
				return tc.answer, tc.err
			}}}
			s, relay := &askingSession{}, &approvalRelay{codex: true}
			relay.learn(&agent.Event{})
			relay.observe(&agent.Event{Kind: agent.EventApproval, Approval: &agent.Approval{ID: "req-1"}})
			ctx, run := proto.WithLeaseEpoch(t.Context(), 1), bson.NewObjectID().Hex()
			require.NoError(t, relay.sync(ctx, pool, s, run, "session", 1), "does not wait for the judge")
			require.Empty(t, s.got)
			require.Empty(t, cards, "nobody is asked while the judge looks")
			close(release)
			require.Eventually(t, func() bool {
				if err := relay.sync(ctx, pool, s, run, "session", 1); err != nil {
					t.Error(err)
				}
				mu.Lock()
				defer mu.Unlock()
				return len(s.got) > 0 || len(cards) > 0
			}, 5*time.Second, 5*time.Millisecond)
			require.Equal(t, tc.want, s.got)
			if tc.reason != "" {
				require.Equal(t, tc.reason, cards[0].Pending[0].Reason)
				require.Empty(t, judgements)
				return
			}
			require.Len(t, judgements, 1)
			require.Equal(t, "claude-sonnet-5-6", judgements[0].Model)
			require.Equal(t, model.Allow == judgements[0].Decision, s.got[0].Allow)
		})
	}
}

// After a restart the runner sees the request again. The owner has it, and an
// answer saved meanwhile must still reach the agent.
func TestApprovalRelay_JudgesNothingTheOwnerHas(t *testing.T) {
	run := bson.NewObjectID().Hex()
	s, relay := &askingSession{}, &approvalRelay{codex: true}
	relay.learn(&agent.Event{})
	relay.observe(&agent.Event{Kind: agent.EventApproval, Approval: &agent.Approval{ID: "req-1"}})
	key, err := approvalHandle(run, "session", 1, nil, &s.Pending()[0])
	require.NoError(t, err)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q proto.ApprovalExchange
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
		}
		out := proto.ApprovalReply{Judge: &proto.JudgeTask{}, Pending: []proto.SessionApproval{{Handle: key, Request: "req-1", Tool: "Bash", Reason: "unclear"}}}
		if q.Op == proto.ApprovalSync {
			if len(q.Pending) != 1 || q.Pending[0].Reason != "unclear" {
				t.Errorf("the card is lost: %+v", q.Pending)
			}
			out.Pending[0].Decision = proto.Allow
		}
		if err := json.NewEncoder(w).Encode(out); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	pool := &keeperPool{hub: NewClient(srv.URL, "token"), log: zap.NewNop(), judge: &judge{Ask: func(context.Context, string, string, string) (string, error) {
		t.Error("judged again")
		return "", nil
	}}}
	require.NoError(t, relay.sync(proto.WithLeaseEpoch(t.Context(), 1), pool, s, run, "session", 1))
	require.Equal(t, []agent.Decision{{Allow: true}}, s.got)
}
