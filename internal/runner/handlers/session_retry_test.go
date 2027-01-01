package handlers_test

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/secretmark"
	"iamhero.dev/pkg/utc"
)

// retryButton is the button itself: a line of text that stands in its place has the same id.
var retryButton = regexp.MustCompile(`<button[^>]*\bid="session-retry-button"[^>]*>`)

func TestWebRetry_OneAtATime(t *testing.T) {
	a := newApprovalEnv(t)
	_, body := a.send(t, "alice", "retry", hex(), "", 1)
	require.Contains(t, body, "There is nothing to retry. Nothing was sent.")
	// A runner cannot ask for a retry itself.
	code, _ := a.runner(t, fmt.Sprintf(proto.PathSessionCommandsFmt, a.run), 1, proto.CommandRequest{Op: proto.CommandEnqueue, Session: approvalSession, ID: hex(), Kind: proto.CommandRetry, Text: "x", Expires: utc.Now().Add(time.Minute)})
	require.Equal(t, http.StatusUnprocessableEntity, code)
	relaunch := fmt.Sprintf(proto.PathRelaunchFmt, a.run)
	code, _ = a.runner(t, relaunch, 1, struct{}{})
	require.Equal(t, http.StatusNotFound, code, "no credentials for a healthy session")

	a.loseAgent(t)
	page := a.page(t)
	require.Contains(t, page, `id="session-retry-button"`)
	require.NotContains(t, page, `id="session-message-text"`)
	asked := a.queues(t)
	id := hex()
	_, body = a.send(t, "alice", "retry", id, "", 1)
	require.Contains(t, body, "Retry is on its way")
	require.Equal(t, []string{proto.CommandRetry, id, ""}, []string{(*asked)[0].Kind, (*asked)[0].ID, (*asked)[0].Text})

	a.refuses("A retry is already on its way.")
	_, body = a.send(t, "alice", "retry", hex(), "", 1)
	require.Contains(t, body, "already on its way")

	code, _ = a.runner(t, relaunch, 2, struct{}{})
	require.Equal(t, http.StatusConflict, code, "an old lease gets no credentials")
	code, body = a.runner(t, relaunch, 1, struct{}{})
	require.Equal(t, http.StatusOK, code, body)
	// What the store writes when the new keeper resumes the session.
	a.state(proto.CommandExecuted)
	a.set(t, bson.E{Key: "keeperIssue", Value: ""}, bson.E{Key: "state", Value: model.RunRunning})
	require.Contains(t, a.refresh(t, "0"), `id="session-message-text"`, "the field is back without a reload")
}

// The agent is lost again and nobody takes the second retry: its row says so, and the page
// offers Retry once more. What the store makes of a late repeat is tested there.
func TestWebRetry_AnExpiredRetryCanBePressedAgain(t *testing.T) {
	a := newApprovalEnv(t)
	a.queues(t)
	a.loseAgent(t)
	a.send(t, "alice", "retry", hex(), "", 1)
	a.state(proto.CommandExecuted)
	a.set(t, bson.E{Key: "keeperIssue", Value: ""}, bson.E{Key: "state", Value: model.RunRunning})

	a.loseAgent(t)
	a.send(t, "alice", "retry", hex(), "", 1)
	require.Empty(t, retryButton.FindString(a.page(t)), "it is on its way")
	a.state(proto.CommandExpired)
	page := a.page(t)
	button := retryButton.FindString(page)
	require.NotEmpty(t, button, "it can be pressed again")
	require.NotContains(t, strings.ReplaceAll(button, "disabled:", ""), "disabled", "but for the classes of its look")
	require.NotContains(t, page, "Retry is on its way")
	_, rows, _ := strings.Cut(page, `id="session-sent"`)
	newest, older, found := strings.Cut(rows, "</li>")
	require.True(t, found)
	require.Contains(t, newest, "not sent")
	require.Contains(t, newest, "The runner did not take it in 5 minutes.")
	older, _, found = strings.Cut(older, "</li>")
	require.True(t, found, "the first retry has its row")
	require.NotContains(t, older, "not sent", "the first one was taken")

	_, body := a.send(t, "alice", "retry", hex(), "", 1)
	require.Contains(t, body, "Retry is on its way")
}

// Only a session its runner still holds can be continued; the page says what
// to do about the others.
func TestWebRetry_CannotContinue(t *testing.T) {
	a := newApprovalEnv(t)
	a.loseAgent(t)
	for issue, want := range map[string]string{model.KeeperExpired: "It cannot be continued.", model.KeeperFailed: "Start a new run"} {
		a.set(t, bson.E{Key: "keeperIssue", Value: issue})
		page := a.page(t)
		require.Contains(t, page, want)
		require.Empty(t, retryButton.FindString(page))
		_, body := a.send(t, "alice", "retry", hex(), "", 1)
		require.Contains(t, body, want)
	}
}

// Every retry adds credentials to mask. A full batch of unbroken text, the
// worst case for the search, stays in the budget however many there were.
func TestWebRetry_BatchBudgetAfterManyRetries(t *testing.T) {
	a := newApprovalEnv(t)
	key := "planted-endpoint-key-" + strings.Repeat("k", 27)
	var last string
	for i := range 20 {
		last = fmt.Sprintf("planted-token-%050d", i)
		marks, err := secretmark.Extend(a.stored(t).SecretMarks, last, key)
		require.NoError(t, err)
		a.set(t, bson.E{Key: "secretMarks", Value: marks})
	}
	dockertool.WithinBudget(t, 80*time.Millisecond, func() {
		b := proto.SessionBatch{}
		for range 8 {
			a.seq++
			b.Events = append(b.Events, agent.Event{Kind: agent.EventText, Seq: a.seq, Text: strings.Repeat("x", 30000) + last + "/" + key})
		}
		b.LastSeq = a.seq
		code, body := a.runner(t, fmt.Sprintf(proto.PathSessionEventsFmt, a.run), 1, b)
		require.Equal(t, http.StatusOK, code, body)
	})
	require.GreaterOrEqual(t, len(a.rows), 8)
	stored := fmt.Sprint(a.rows)
	require.Contains(t, stored, secretmark.Masked)
	require.NotContains(t, stored, last)
	require.NotContains(t, stored, key)
}
