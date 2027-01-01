package handlers_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// waited makes the open request as old as given.
func (a *approvalEnv) waited(t *testing.T, d time.Duration) {
	t.Helper()
	pending := a.stored(t).PendingApprovals()
	require.NotEmpty(t, pending)
	pending[0].Since = utc.Now().Add(-d)
	a.set(t, bson.E{Key: "sessionApprovals.pending", Value: pending})
}

func (a *approvalEnv) startedByOrchestrator(t *testing.T) {
	t.Helper()
	a.set(t, bson.E{Key: "slot", Value: "executor-1"})
}

// The deny of a request nobody answered is written by the service before the
// list is exchanged, so the runner's sync gets it with the message.
func TestUnanswered_ARequestOfAnOrchestratorsRunIsRefused(t *testing.T) {
	a := newApprovalEnv(t)
	got := a.keepsDecisions()
	a.startedByOrchestrator(t)
	handle := strings.Repeat("a", 64)
	a.ask(t, handle, "req-1", "Bash", `{"command":"make all"}`)
	first := a.stored(t).PendingApprovals()[0].Since
	require.WithinDuration(t, utc.Now(), first, time.Minute, "the service dates a new request")
	require.Contains(t, a.page(t), first.Add(model.AnswerTime).UTC().Format("15:04 UTC")+"</time>, or it is denied")

	ask := proto.SessionApproval{Handle: handle, Request: "req-1", Tool: "Bash"}
	require.Empty(t, *got, "a person still has time")
	a.waited(t, model.AnswerTime)
	a.pending(t, ask)
	require.Len(t, *got, 1)
	rec := (*got)[0]
	require.Equal(t, []string{model.RefusedUnanswered, model.Deny, "Bash", ""}, []string{rec.Via, rec.Decision, rec.Tool, rec.ActorID})
	require.Contains(t, a.page(t), model.RefusedUnanswered)
	_, body := a.click(t, "alice", handle, proto.Deny, 1)
	require.Contains(t, body, "nobody answered in time")
}

func TestUnanswered_APersonsRunWaits(t *testing.T) {
	a := newApprovalEnv(t)
	got := a.keepsDecisions()
	ask := proto.SessionApproval{Handle: strings.Repeat("b", 64), Request: "req-1", Tool: "Bash"}
	a.ask(t, ask.Handle, ask.Request, ask.Tool, `{"command":"make all"}`)
	a.waited(t, 24*time.Hour)
	require.NotContains(t, a.page(t), "or it is denied")
	require.Empty(t, a.pending(t, ask).Pending[0].Decision)
	require.Empty(t, *got)
}

func TestUnanswered_AnAnswerInTimeCounts(t *testing.T) {
	a := newApprovalEnv(t)
	got := a.keepsDecisions()
	a.startedByOrchestrator(t)
	handle := strings.Repeat("c", 64)
	a.ask(t, handle, "req-1", "Bash", `{"command":"make all"}`)
	code, body := a.click(t, "alice", handle, proto.Allow, 1)
	require.Equal(t, http.StatusOK, code, body)
	a.waited(t, time.Hour)
	_, body = a.click(t, "alice", handle, proto.Deny, 1)
	require.Contains(t, body, "already answered: allow")
	require.Len(t, *got, 2, "the two answers, and no refusal for lack of one")
	require.Equal(t, []string{model.ApprovedOnWeb, model.ApprovedOnWeb}, []string{(*got)[0].Via, (*got)[1].Via})
}

// The runner did not ask since the time was over, as when it was offline.
func TestUnanswered_ALateAnswerDoesNotCount(t *testing.T) {
	handle := strings.Repeat("d", 64)
	for name, answer := range map[string]func(*testing.T, *approvalEnv) (int, string){
		"allow on the page": func(t *testing.T, a *approvalEnv) (int, string) {
			return a.click(t, "alice", handle, proto.Allow, 1)
		},
		"deny on the page": func(t *testing.T, a *approvalEnv) (int, string) {
			return a.click(t, "alice", handle, proto.Deny, 1)
		},
		"allow on the paired machine": func(t *testing.T, a *approvalEnv) (int, string) {
			return a.runner(t, fmt.Sprintf(proto.PathSessionApprovalFmt, a.run), 1, proto.ApprovalExchange{Op: proto.ApprovalAnswer, Session: approvalSession, Handle: handle, Decision: proto.Allow})
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := newApprovalEnv(t)
			got := a.keepsDecisions()
			a.startedByOrchestrator(t)
			a.ask(t, handle, "req-1", "Bash", `{"command":"make all"}`)
			a.waited(t, model.AnswerTime+time.Minute)
			code, body := answer(t, a)
			require.Contains(t, body, "nobody answered in time", code)

			require.Len(t, *got, 2, "the refusal is written before the late answer")
			rec := (*got)[0]
			require.Equal(t, []string{model.RefusedUnanswered, model.Deny, ""}, []string{rec.Via, rec.Decision, rec.ActorID})
			reply := a.pending(t, proto.SessionApproval{Handle: handle, Request: "req-1", Tool: "Bash"}).Pending
			require.Equal(t, model.UnansweredMessage, reply[0].Message, "what the agent is told")
		})
	}
}

// The same for a hosted review, which has no slot; its agent is told to end in a verdict.
func TestUnanswered_ARequestOfAReviewIsRefused(t *testing.T) {
	for name, job := range map[string]model.CommitReview{
		"a commit":   {SHA: "0123456"},
		"a reading":  {Reading: bson.NewObjectID()},
		"a decision": {Decision: bson.NewObjectID()},
	} {
		t.Run(name, func(t *testing.T) {
			a := newApprovalEnv(t)
			got := a.keepsDecisions()
			a.set(t, bson.E{Key: "reviewCommit", Value: job})
			handle := strings.Repeat("e", 64)
			a.ask(t, handle, "req-1", "Bash", `{"command":"make all"}`)
			a.waited(t, model.AnswerTime)

			ask := proto.SessionApproval{Handle: handle, Request: "req-1", Tool: "Bash"}
			reply := a.pending(t, ask).Pending
			require.Equal(t, model.UnansweredReviewMessage, reply[0].Message)
			a.pending(t, ask)
			require.Len(t, *got, 1, "refused once")
			require.Equal(t, model.RefusedUnanswered, (*got)[0].Via)
		})
	}
}

// Another writer refuses the request between the read of the run and the write of this sync.
// The sync still gets the message with the denial.
func TestUnanswered_ASyncThatLosesTheRefusalStillExplainsIt(t *testing.T) {
	a := newApprovalEnv(t)
	a.startedByOrchestrator(t)
	handle := strings.Repeat("f", 64)
	a.ask(t, handle, "req-1", "Bash", `{"command":"make all"}`)
	a.waited(t, model.AnswerTime)
	a.approvals.EXPECT().Answer(a.underLease(), a.theRun(), mock.Anything).RunAndReturn(
		func(_ context.Context, _ *model.Run, rec *model.ApprovalRecord) (bool, error) {
			pending := a.stored(t).PendingApprovals()
			pending[0].Decision, pending[0].Via = model.Deny, rec.Via
			a.set(t, bson.E{Key: "approvalLog", Value: []model.ApprovalRecord{*rec}}, bson.E{Key: "sessionApprovals.pending", Value: pending})
			return false, nil
		}).Once()

	reply := a.pending(t, proto.SessionApproval{Handle: handle, Request: "req-1", Tool: "Bash"}).Pending
	require.Equal(t, model.Deny, reply[0].Decision)
	require.Equal(t, model.UnansweredMessage, reply[0].Message)
}
