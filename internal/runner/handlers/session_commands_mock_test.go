package handlers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
)

func hex() string { return bson.NewObjectID().Hex() }

// queues lets the store take what people send, and counts it.
func (a *approvalEnv) queues(t *testing.T) *[]proto.CommandRequest {
	t.Helper()
	asked := &[]proto.CommandRequest{}
	a.commands.EXPECT().Commands(a.underLease(), a.theRun(), mock.Anything).RunAndReturn(
		func(_ context.Context, _ *model.Run, q *proto.CommandRequest) (proto.CommandReply, error) {
			a.mu.Lock()
			defer a.mu.Unlock()
			if why := a.refusal; why != "" {
				a.refusal = ""
				return proto.CommandReply{}, errx.Conflict(why)
			}
			// Fiber reuses the memory of a form value after the request.
			q.ID, q.Text, q.By = strings.Clone(q.ID), strings.Clone(q.Text), strings.Clone(q.By)
			*asked = append(*asked, *q)
			a.sent = append(a.sent, proto.SessionCommand{ID: q.ID, Kind: q.Kind, Text: q.Text, By: q.By, State: proto.CommandQueued, Expires: q.Expires})
			return proto.CommandReply{}, nil
		})
	return asked
}

// refuses is the store's answer to the next command; queues must be set.
func (a *approvalEnv) refuses(why string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.refusal = why
}

// state is what the store says about the command the runner took.
func (a *approvalEnv) state(state string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sent[len(a.sent)-1].State = state
}

// send posts one of the panel's forms ("messages" or "retry").
func (a *approvalEnv) send(t *testing.T, who, form, id, text string, epoch int, change ...func(*http.Request)) (status int, answer string) {
	t.Helper()
	req := pageReq("/runner-sessions/"+a.run+"/"+form, url.Values{"id": {id}, "text": {text}, "epoch": {fmt.Sprint(epoch)}}, who)
	for _, f := range change {
		f(req)
	}
	return a.do(t, req)
}

func (a *approvalEnv) refresh(t *testing.T, sent string) string {
	t.Helper()
	return a.update(t, "?v=3&after=0&sent="+sent)
}

// command is one call of the runner to the command exchange.
func (a *approvalEnv) command(t *testing.T, q *proto.CommandRequest) proto.CommandReply {
	t.Helper()
	q.Session = approvalSession
	code, body := a.runner(t, fmt.Sprintf(proto.PathSessionCommandsFmt, a.run), 1, q)
	require.Equal(t, http.StatusOK, code, body)
	var out proto.CommandReply
	require.NoError(t, json.Unmarshal([]byte(body), &out))
	return out
}

// loseAgentAs is the runner's report that it has no contact with the agent.
func (a *approvalEnv) loseAgentAs(t *testing.T, issue string) {
	t.Helper()
	code, body := a.runner(t, fmt.Sprintf(proto.PathReportFmt, a.run), 1, proto.Report{State: model.RunPreparing, SessionID: approvalSession, KeeperSession: true, KeeperIssue: issue})
	require.Equal(t, http.StatusOK, code, body)
}

func (a *approvalEnv) loseAgent(t *testing.T) {
	t.Helper()
	a.loseAgentAs(t, model.KeeperLost)
}
