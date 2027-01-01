package handlers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// expectExchange takes one sync with exactly ask and then one list request.
func (a *approvalEnv) expectExchange(t *testing.T, ask proto.SessionApproval) {
	t.Helper()
	a.approvals.ExpectedCalls = nil // this test names what the exchange must get
	a.approvals.EXPECT().Exchange(a.underLease(), a.theRun(), mock.MatchedBy(func(q *proto.ApprovalExchange) bool {
		return q.Op == proto.ApprovalSync && q.Session == approvalSession && len(q.Pending) == 1 &&
			q.Pending[0].Handle == ask.Handle && q.Pending[0].Request == ask.Request && q.Pending[0].Tool == ask.Tool
	})).RunAndReturn(func(context.Context, *model.Run, *proto.ApprovalExchange) (proto.ApprovalReply, error) {
		slot := model.ApprovalSlot{Epoch: 1, Session: approvalSession, Pending: []proto.SessionApproval{ask}}
		a.set(t, bson.E{Key: "sessionApprovals", Value: slot})
		return proto.ApprovalReply{Pending: slot.Pending}, nil
	}).Once()
	a.approvals.EXPECT().Exchange(a.underLease(), a.theRun(), mock.MatchedBy(func(q *proto.ApprovalExchange) bool {
		return q.Op == proto.ApprovalList && q.Session == approvalSession && len(q.Pending) == 0
	})).Return(proto.ApprovalReply{}, nil).Once()
}

// What a paired runner gets: its own machine, its lease and its session only,
// and the store's answer to one decision for a request.
func TestSessionApprovalExchange(t *testing.T) {
	a := newApprovalEnv(t)
	other := a.pairAs(t, "alice")
	ask := proto.SessionApproval{Handle: strings.Repeat("a", 64), Request: "$request", Tool: "AskUserQuestion"}
	sync := proto.ApprovalExchange{Session: approvalSession, Op: proto.ApprovalSync, Pending: []proto.SessionApproval{ask}}
	post := func(token string, epoch int, in any) (int, string) {
		raw, err := json.Marshal(in)
		require.NoError(t, err)
		req := jsonReq(fmt.Sprintf(proto.PathSessionApprovalFmt, a.run), string(raw), token)
		req.Header.Set(proto.LeaseHeader, fmt.Sprint(epoch))
		return a.do(t, req)
	}
	a.expectExchange(t, ask)
	status, body := post(a.token, 1, sync)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, ask.Request, "the store's list goes to the runner")

	// The store takes one answer and no second one.
	rec := mock.MatchedBy(func(rec *model.ApprovalRecord) bool {
		return rec.Handle == ask.Handle && rec.Tool == ask.Tool && rec.Decision == proto.Deny && rec.Via == model.ApprovedOnRunner
	})
	a.approvals.EXPECT().Answer(a.underLease(), a.theRun(), rec).Return(true, nil).Once()
	a.approvals.EXPECT().Answer(a.underLease(), a.theRun(), rec).Return(false, nil).Once()
	answer := proto.ApprovalExchange{Op: proto.ApprovalAnswer, Session: approvalSession, Handle: ask.Handle, Decision: proto.Deny}
	status, _ = post(other, 1, answer)
	require.Equal(t, http.StatusNotFound, status)
	status, _ = post(a.token, 2, answer)
	require.Equal(t, http.StatusConflict, status)
	wrong := answer
	wrong.Session = "another"
	status, _ = post(a.token, 1, wrong)
	require.Equal(t, http.StatusNotFound, status)
	status, body = post(a.token, 1, answer)
	require.Equal(t, http.StatusOK, status, body)
	status, body = post(a.token, 1, answer)
	require.Equal(t, http.StatusConflict, status, body)

	code, body := a.runner(t, fmt.Sprintf(proto.PathReportFmt, a.run), 1, proto.Report{State: model.RunExited, ExitCode: new(int)})
	require.Equal(t, http.StatusOK, code, body)
	status, _ = post(a.token, 1, sync)
	require.Equal(t, http.StatusNotFound, status)
}
