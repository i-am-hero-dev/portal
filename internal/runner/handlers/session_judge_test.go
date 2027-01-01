package handlers_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// become turns the leased run into another kind of session.
func (a *approvalEnv) become(t *testing.T, set bson.M) {
	t.Helper()
	for k, v := range set {
		a.set(t, bson.E{Key: k, Value: v})
	}
}

func (a *approvalEnv) exchange(t *testing.T, q *proto.ApprovalExchange) (status int, reply proto.ApprovalReply) {
	t.Helper()
	q.Session = approvalSession
	status, body := a.runner(t, fmt.Sprintf(proto.PathSessionApprovalFmt, a.run), 1, q)
	if status == http.StatusOK {
		require.NoError(t, json.Unmarshal([]byte(body), &reply))
	}
	return status, reply
}

func judgement(c, tool, decision string) *proto.ApprovalExchange {
	return &proto.ApprovalExchange{Op: proto.ApprovalJudge, Handle: strings.Repeat(c, 64), Tool: tool, Decision: decision, Model: "claude-sonnet-5-6", Reason: "a local commit"}
}

// A sandboxed session has no judge, and nobody can record a decision in its name.
func TestJudge_NotForASandbox(t *testing.T) {
	a := newApprovalEnv(t)
	code, reply := a.exchange(t, &proto.ApprovalExchange{Op: proto.ApprovalRules})
	require.Equal(t, http.StatusOK, code)
	require.Nil(t, reply.Judge)
	code, _ = a.exchange(t, judgement("a", "Bash", model.Allow))
	require.Equal(t, http.StatusConflict, code)
}

func TestJudge_CodexSession(t *testing.T) {
	a := newApprovalEnv(t, "allow Bash(git status*)")
	got := a.keepsDecisions()
	a.become(t, bson.M{"mode": model.ModeAuto, "pipeline": model.CodexPipeline})
	code, reply := a.exchange(t, &proto.ApprovalExchange{Op: proto.ApprovalRules})
	require.Equal(t, http.StatusOK, code)
	require.NotNil(t, reply.Judge)
	require.Contains(t, reply.Judge.Text, "Done criteria")
	require.Equal(t, "hero/DEMO-7", reply.Judge.Branch)
	require.Equal(t, []string{"acme/shop"}, reply.Judge.Repos, "the run names none: the repos of its project")
	require.Contains(t, reply.Rules, "allow Bash(git status*)")

	code, _ = a.exchange(t, judgement("a", "Bash", model.Allow))
	require.Equal(t, http.StatusOK, code)
	code, _ = a.exchange(t, judgement("a", "Bash", model.Allow))
	require.Equal(t, http.StatusOK, code, "a repeated send after a lost reply")
	code, _ = a.exchange(t, judgement("a", "Bash", model.Deny))
	require.Equal(t, http.StatusConflict, code, "one decision for a request")
	code, _ = a.exchange(t, judgement("b", model.QuestionTool, model.Allow))
	require.Equal(t, http.StatusConflict, code)
	code, _ = a.exchange(t, judgement("b", "Bash", model.AskOwner))
	require.Equal(t, http.StatusConflict, code, "it goes to the card")

	require.Len(t, *got, 3, "the judgement, its repeat and the other decision: the store takes one")
	require.Equal(t, []string{model.ApprovedByJudge, "claude-sonnet-5-6 · a local commit"}, []string{(*got)[0].Via, (*got)[0].Rule})

	a.ask(t, strings.Repeat("c", 64), "req-c", "Bash", `{"command":"make release"}`)
	a.pending(t, proto.SessionApproval{Handle: strings.Repeat("d", 64), Request: "req-d", Tool: "Bash", Reason: "claude-sonnet-5-6 · it publishes"})
	require.Equal(t, "claude-sonnet-5-6 · it publishes", a.stored(t).PendingApprovals()[0].Reason, "the store gets the judge's reason")
	code, _ = a.exchange(t, judgement("d", "Bash", model.Allow))
	require.Equal(t, http.StatusConflict, code, "a person has it already")
}

func TestJudge_TerminalSession(t *testing.T) {
	a := newApprovalEnv(t, "allow Bash(git *)", "deny Bash(make *)")
	got := a.keepsDecisions()
	a.become(t, bson.M{"mode": model.ModeHandsOn, "keeperSession": false})
	code, reply := a.exchange(t, &proto.ApprovalExchange{Op: proto.ApprovalRules})
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, []string{"deny Bash(make *)"}, reply.Rules, "on the bare machine only the deny rules count")
	require.NotNil(t, reply.Judge)
	a.become(t, bson.M{"repos": []string{"acme/site"}})
	_, reply = a.exchange(t, &proto.ApprovalExchange{Op: proto.ApprovalRules})
	require.Equal(t, []string{"acme/site"}, reply.Judge.Repos)
	code, _ = a.exchange(t, &proto.ApprovalExchange{Op: proto.ApprovalSync})
	require.Equal(t, http.StatusNotFound, code, "it has no cards")

	a.become(t, bson.M{"state": model.RunWaiting, "waitingAt": utc.Now()}) // the dialog is open already
	code, _ = a.exchange(t, judgement("a", "Bash", model.Deny))
	require.Equal(t, http.StatusOK, code)
	code, _ = a.exchange(t, judgement("b", "Bash", model.AskOwner))
	require.Equal(t, http.StatusOK, code)
	require.Len(t, *got, 2)
	require.Equal(t, []string{model.Deny, model.AskOwner}, []string{(*got)[0].Decision, (*got)[1].Decision})
	require.NotNil(t, a.stored(t).LeftToOwner())

	a.become(t, bson.M{"cancelRequested": true})
	code, _ = a.exchange(t, judgement("e", "Bash", model.Allow))
	require.NotEqual(t, http.StatusOK, code, "a stopping run")
}
