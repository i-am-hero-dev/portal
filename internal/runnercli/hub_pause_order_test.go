package runnercli

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

const (
	commandsPath = proto.APIPrefix + "runs/run1/commands"
	reportPath   = proto.APIPrefix + "runs/run1/report"
	tokenPath    = proto.APIPrefix + "runs/run1/pull-token"
)

// A refusal of one second is over long before the next poll or token: the polls stay back
// all the same, and the token of a review that starts then is the first to go out.
func TestHubPause_AGitTokenGoesFirst(t *testing.T) {
	c, hub, at := pausedClient(t, map[string]string{approvalPath: "1"})
	hub.answer[tokenPath] = `{"token":"ghs_demo"}`
	requireRefused(t, sendAs(c, approvalPath, &proto.ApprovalExchange{Op: proto.ApprovalSync}))

	at(5 * time.Second)
	requireRefused(t, send(c, proto.PathLease))
	requireRefused(t, send(c, proto.PathTestLease))
	requireRefused(t, send(c, proto.PathResolutionLease))
	requireRefused(t, sendAs(c, approvalPath, &proto.ApprovalExchange{Op: proto.ApprovalSync}))
	requireRefused(t, sendAs(c, commandsPath, &proto.CommandRequest{Op: proto.CommandNext}))
	requireRefused(t, sendAs(c, commandsPath, &proto.CommandRequest{Op: proto.CommandPending}))
	require.NoError(t, sendAs(c, commandsPath, &proto.CommandRequest{Op: proto.CommandClose}), "a change is no poll")
	token, err := c.PullToken(t.Context(), "run1", "acme/app")
	require.NoError(t, err)
	assert.Equal(t, "ghs_demo", token)

	at(pollQuiet + time.Second)
	require.NoError(t, send(c, proto.PathLease))
	assert.Equal(t, []string{approvalPath, commandsPath, tokenPath, proto.PathLease}, hub.sent())
}

// What changes the state of a session is not refused while a limit and a Git call are ahead
// of it: it waits and reaches the hub once.
func TestHubPause_AStateChangeWaitsAndIsSentOnce(t *testing.T) {
	c, hub, _ := pausedClient(t, nil)
	c.pause.now = utc.Now
	start := utc.Now()
	c.pause.close(bucketAPI, "1")
	c.pause.close(bucketBeat, "1")
	changes := map[string]any{
		commandsPath:                 &proto.CommandRequest{Op: proto.CommandOpen},
		commandsPath + "?peek":       &proto.CommandRequest{Op: proto.CommandPeek},
		commandsPath + "?close":      &proto.CommandRequest{Op: proto.CommandClose},
		approvalPath:                 &proto.ApprovalExchange{Op: proto.ApprovalRules},
		approvalPath + "?settle":     &proto.ApprovalExchange{Op: proto.ApprovalSettle},
		reportPath:                   &proto.Report{},
		proto.APIPrefix + "repo/pin": struct{}{},
	}
	done := make(chan error, len(changes)+1)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	go func() {
		_, err := c.PullToken(ctx, "run1", "acme/app")
		done <- err
	}()
	for path, body := range changes {
		go func() {
			var out struct{}
			done <- c.post(ctx, path, body, &out)
		}()
	}
	for range len(changes) + 1 {
		require.NoError(t, <-done)
	}
	assert.GreaterOrEqual(t, utc.Now().Sub(start), time.Second, "none went out before the named time")
	assert.Len(t, hub.sent(), len(changes)+1)
}

func TestHubPause_EveryBucketWaitsItsOwnTime(t *testing.T) {
	logPath := proto.APIPrefix + "runs/run1/log"
	testBeat := proto.APIPrefix + "tests/job1"
	c, hub, at := pausedClient(t, map[string]string{proto.PathPairPoll: "29", logPath: "29"})

	requireRefused(t, send(c, proto.PathPairPoll))
	requireRefused(t, send(c, proto.PathPairPoll))
	require.NoError(t, send(c, proto.PathLease), "a refused pairing stops only the pairing")

	// A timed refusal of the log is that of the API's shared limit.
	require.Error(t, c.SendLog(t.Context(), "run1", "a line\n", false))
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	requireRefused(t, c.SendLog(ctx, "run1", "a line\n", false))
	requireRefused(t, c.AttachFile(ctx, "run1", "a.txt", []byte("x")))
	requireRefused(t, c.AttachShot(ctx, "run1", "a.png", []byte("x")))
	requireRefused(t, send(c, proto.PathLease))
	requireRefused(t, send(c, testBeat))
	_, err := c.RepoAccess(t.Context(), "acme/app") // no deadline: it must not wait all the same
	requireRefused(t, err)
	require.NoError(t, send(c, proto.PathHello))
	assert.Equal(t, []string{proto.PathPairPoll, proto.PathLease, logPath, proto.PathHello}, hub.sent())

	at(time.Minute)
	require.NoError(t, send(c, testBeat))
	require.NoError(t, send(c, proto.PathPairPoll))
	require.NoError(t, c.SendLog(t.Context(), "run1", "a line\n", false))
}

// A person's Stop ends the wait, not the runner's work on the session.
func TestHubPause_AStopEndsTheWait(t *testing.T) {
	c, hub, _ := pausedClient(t, nil)
	c.pause.close(bucketAPI, "29")
	stop := make(chan struct{})
	close(stop)
	var out struct{}
	requireRefused(t, c.post(untilStop(t.Context(), stop), commandsPath, &proto.CommandRequest{Op: proto.CommandClose}, &out))
	assert.Empty(t, hub.sent())
}
