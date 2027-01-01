package runnercli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// askingSession waits for one approval and keeps the answer.
type askingSession struct {
	agent.Session
	got []agent.Decision
}

func (*askingSession) Pending() []agent.Approval {
	return []agent.Approval{{ID: "req-1", Tool: "Bash", Input: json.RawMessage(`{"command":"make all"}`)}}
}

func (s *askingSession) Approve(_ context.Context, _ string, d agent.Decision) error {
	s.got = append(s.got, d)
	return nil
}

func TestApprovalRelay_TellsTheAgentWhy(t *testing.T) {
	for name, tc := range map[string]struct{ message, want string }{
		"nobody answered": {model.UnansweredMessage, model.UnansweredMessage},
		"a person":        {"", "Denied by the runner operator"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var q proto.ApprovalExchange
				if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
					t.Error(err)
				}
				for i := range q.Pending {
					q.Pending[i].Decision, q.Pending[i].Message = proto.Deny, tc.message
				}
				if err := json.NewEncoder(w).Encode(proto.ApprovalReply{Pending: q.Pending}); err != nil {
					t.Error(err)
				}
			}))
			defer srv.Close()
			s, relay := &askingSession{}, &approvalRelay{}
			relay.observe(&agent.Event{Kind: agent.EventApproval, Source: &agent.Source{}, Approval: &agent.Approval{ID: "req-1"}})
			ctx := proto.WithLeaseEpoch(t.Context(), 1)
			pool := &keeperPool{hub: NewClient(srv.URL, "token"), log: zap.NewNop()}
			require.NoError(t, relay.sync(ctx, pool, s, bson.NewObjectID().Hex(), "session", 1))
			require.Equal(t, []agent.Decision{{Message: tc.want}}, s.got)
		})
	}
}
