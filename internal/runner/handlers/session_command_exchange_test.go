package handlers_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// The runner's side of the queue: its own machine, session and lease, and a
// valid operation reach the store as they were sent.
func TestSessionCommandExchange(t *testing.T) {
	a := newApprovalEnv(t)
	path := fmt.Sprintf(proto.PathSessionCommandsFmt, a.run)
	a.commands.EXPECT().Commands(a.underLease(), a.theRun(), mock.MatchedBy(func(q *proto.CommandRequest) bool {
		return q.Op == proto.CommandReceipt && q.Session == approvalSession && q.ID == "c-1" && q.Keeper == "keeper-one" && q.State == proto.CommandDelivered
	})).RunAndReturn(func(context.Context, *model.Run, *proto.CommandRequest) (proto.CommandReply, error) {
		return proto.CommandReply{Command: &proto.SessionCommand{ID: "c-1"}, Grant: true}, nil
	}).Once()
	got := a.command(t, &proto.CommandRequest{Op: proto.CommandReceipt, ID: "c-1", Keeper: "keeper-one", State: proto.CommandDelivered})
	require.Equal(t, "c-1", got.Command.ID, "the store's reply goes to the runner")
	require.True(t, got.Grant)

	next := proto.CommandRequest{Op: proto.CommandNext, Session: approvalSession}
	code, _ := a.runner(t, path, 2, next)
	require.Equal(t, http.StatusConflict, code, "an old or unknown lease")
	other := next
	other.Session = "another"
	code, _ = a.runner(t, path, 1, other)
	require.Equal(t, http.StatusNotFound, code)
	code, _ = a.runner(t, path, 1, proto.CommandRequest{Op: "made-up", Session: approvalSession})
	require.Equal(t, http.StatusUnprocessableEntity, code)
	a.token = a.pairAs(t, "alice")
	code, _ = a.runner(t, path, 1, next)
	require.Equal(t, http.StatusNotFound, code, "another machine")
}
