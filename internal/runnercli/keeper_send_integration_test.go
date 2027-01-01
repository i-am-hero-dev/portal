//go:build night

package runnercli

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/errx"
)

const selfCheck = "Treat the interrupted call as unconfirmed"

// The runner loses every confirmation for a while and is then restarted. The
// hub offers the same command again; the agent has read it once.
func TestWebMessageIsDeliveredOnce(t *testing.T) {
	t.Parallel()
	e := newSendEnv(t)
	msg := e.web("also update the changelog")
	var lost atomic.Int32
	e.losing(func(q *proto.CommandRequest) bool {
		if q.ID != msg.ID || q.Op == proto.CommandNext {
			return false
		}
		lost.Add(1)
		return true
	})
	require.NoError(t, e.cmds.SendOnWeb(e.person(), msg))
	require.NoError(t, e.cmds.SendOnWeb(e.person(), msg), "the same form sent twice is one message")
	require.True(t, e.waitForHub(func() bool { return lost.Load() > 0 }, 20*time.Second))
	e.stop() // not one confirmation came before this
	e.losing(nil)
	e.open()
	e.executed(msg.ID)
	require.Equal(t, 1, e.messages("also update the changelog"))
	require.Equal(t, 1, strings.Count(e.log(), "START "))
	e.finishes()
}

// Several messages in a row all arrive, in order.
func TestWebMessagesInARow(t *testing.T) {
	t.Parallel()
	e := newSendEnv(t)
	one, two := e.web("first remark"), e.web("second remark")
	require.NoError(t, e.cmds.SendOnWeb(e.person(), one))
	require.NoError(t, e.cmds.SendOnWeb(e.person(), two))
	e.executed(two.ID)
	e.executed(one.ID)
	require.Less(t, strings.Index(e.log(), "first remark"), strings.Index(e.log(), "second remark"))
	e.finishes()
}

func TestRetryFromTheWeb(t *testing.T) {
	t.Parallel()
	for name, lose := range map[string]func(e *sendEnv){
		"runner stays": func(e *sendEnv) { e.kill() },
		"machine restarted": func(e *sendEnv) {
			e.stop()
			e.kill()
			e.open()
		},
		"confirmation lost": func(e *sendEnv) {
			var lost atomic.Int32
			e.losing(func(q *proto.CommandRequest) bool { return q.Op == proto.CommandResume && lost.Add(1) <= 2 })
			e.kill()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := startSendEnv(t, listeningAgent, true, func(e *sendEnv) { e.fastReopen = name == "confirmation lost" })
			lose(e)
			require.True(t, e.waitForHub(func() bool { return e.fresh().KeeperIssue == model.KeeperLost }, 30*time.Second))
			err := e.cmds.SendOnWeb(e.person(), e.web("are you there"))
			require.Equal(t, 409, errx.HTTPStatus(err), "a session without its agent takes no message: %v", err)

			press := e.web("")
			require.NoError(t, e.cmds.RetryOnWeb(e.person(), press))
			err = e.cmds.RetryOnWeb(e.person(), e.web(""))
			require.Equal(t, 409, errx.HTTPStatus(err), "a second press is refused: %v", err)
			e.executed(press.ID)
			err = e.cmds.RetryOnWeb(e.person(), e.web(""))
			require.Equal(t, 409, errx.HTTPStatus(err), "nothing to retry while it runs: %v", err)

			require.Equal(t, 1, e.messages(selfCheck))
			require.Zero(t, e.messages("are you there"))
			require.Empty(t, e.fresh().KeeperIssue)
			starts := strings.Split(e.log(), "START ")
			require.Len(t, starts, 3, "one start and one more for the retry")
			require.Contains(t, starts[2], "planted-second-token-4711")
			require.Contains(t, starts[2], "--resume")
			e.finishes()
		})
	}
}

// A session can lose its agent again after a retry, and is retried again.
func TestRetryTwice(t *testing.T) {
	parallelKeeper(t)
	e := startSendEnv(t, listeningAgent, true, notifyRetry)
	for i := 1; i <= 2; i++ {
		e.kill()
		require.True(t, e.waitForHub(func() bool { return e.fresh().KeeperIssue == model.KeeperLost }, 30*time.Second))
		press := e.web("")
		e.retryOnWeb(press)
		e.executed(press.ID)
		require.Equal(t, i, e.messages(selfCheck))
		require.Equal(t, i, e.fresh().KeeperRetries)
	}
	page, err := e.cmds.Store.(*storage.SessionStore).SessionPage(e.person(), e.fresh(), 50, nil)
	require.NoError(t, err)
	require.Empty(t, page.Missing, "no hole in the stored events")
	e.finishes()
}

// An event can come between the last send and the close of the old host, and the
// hub can refuse it. The new agent starts only when the hub has it: after a few
// tries, or on the next Retry.
func TestRetryKeepsAnEventThatComesWhileTheHostCloses(t *testing.T) {
	t.Parallel()
	for name, refusals := range map[string]int32{"taken": 0, "refused once": 1, "refused by the whole first retry": 4} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := startSendEnv(t, listeningAgent, true, func(e *sendEnv) { e.fastReopen = refusals > 0 })
			s, err := e.pool.hostOf(e.run.ID.Hex()).Get(e.fresh().SessionID)
			require.NoError(t, err)
			e.kill()
			require.True(t, e.waitForHub(func() bool { return e.fresh().KeeperIssue == model.KeeperLost }, 30*time.Second))
			waitForIntervention(t, s.Log())
			var once sync.Once
			var refused atomic.Int32
			e.ingesting(func(b *proto.SessionBatch) bool {
				once.Do(func() { s.Log().Append(agent.Event{Kind: agent.EventIntervention, Text: "a late note"}) })
				return b.Events[0].Text == "a late note" && refused.Add(1) <= refusals
			})
			press := e.web("")
			require.NoError(t, e.cmds.RetryOnWeb(e.person(), press))
			if refusals >= 4 {
				require.True(t, e.waitForHub(func() bool { return e.state(press.ID) == proto.CommandFailed }, 30*time.Second))
				require.Zero(t, e.messages(selfCheck), "no new agent before the hub has the event")
				press = e.web("")
				require.NoError(t, e.cmds.RetryOnWeb(e.person(), press))
			}
			e.executed(press.ID)
			require.True(t, e.stored("a late note"))
			page, err := e.cmds.Store.(*storage.SessionStore).SessionPage(e.person(), e.fresh(), 50, nil)
			require.NoError(t, err)
			require.Empty(t, page.Missing, "no hole in the stored events")
			e.finishes()
		})
	}
}

// The agent died before it confirmed even its first message: it may never have
// heard of the task, so the retry names it.
func TestRetryBeforeTheFirstAnswer(t *testing.T) {
	t.Parallel()
	e := startSendEnv(t, silentAgent, false)
	e.kill()
	require.True(t, e.waitForHub(func() bool { return e.fresh().KeeperIssue == model.KeeperLost }, 30*time.Second))
	press := e.web("")
	require.NoError(t, e.cmds.RetryOnWeb(e.person(), press))
	e.executed(press.ID)
	require.Equal(t, 1, e.messages(selfCheck))
	require.Equal(t, 1, e.messages("The task was: hello"))
	e.finishes()
}

// Stop while the session waits for a retry still ends and cleans it.
func TestStopAHeldSession(t *testing.T) {
	t.Parallel()
	e := startSendEnv(t, listeningAgent, true, func(e *sendEnv) { e.beat = time.Second })
	e.kill()
	require.True(t, e.waitForHub(func() bool { return e.fresh().KeeperIssue == model.KeeperLost }, 30*time.Second))
	_, err := e.runs.StopHostedTask(t.Context(), e.rn.TenantID, e.fresh().TaskID)
	require.NoError(t, err)
	err = e.cmds.RetryOnWeb(e.person(), e.web(""))
	require.Equal(t, 409, errx.HTTPStatus(err), "%v", err)
	require.True(t, e.waitForHub(func() bool { return e.fresh().State == model.RunCleaned }, 40*time.Second))
	require.Zero(t, e.messages(selfCheck))
}

// The hub takes some of the events of the lost host and then refuses the rest.
// The runner goes on from there, on the next Retry and on Stop.
func TestRetryRefusedHalfwayGoesOnFromThere(t *testing.T) {
	t.Parallel()
	for _, stops := range []bool{false, true} {
		t.Run(map[bool]string{false: "retry again", true: "stop"}[stops], func(t *testing.T) {
			t.Parallel()
			e := startSendEnv(t, listeningAgent, true, func(e *sendEnv) { e.beat, e.fastReopen = time.Second, true })
			s, err := e.pool.hostOf(e.run.ID.Hex()).Get(e.fresh().SessionID)
			require.NoError(t, err)
			e.kill()
			require.True(t, e.waitForHub(func() bool { return e.fresh().KeeperIssue == model.KeeperLost }, 30*time.Second))
			for _, text := range []string{"note one", "note two", "note three"} {
				s.Log().Append(agent.Event{Kind: agent.EventIntervention, Text: text})
			}
			var refused atomic.Int32
			e.ingesting(func(b *proto.SessionBatch) bool {
				return b.Events[0].Text == "note three" && refused.Add(1) <= 4
			})
			press := e.web("")
			require.NoError(t, e.cmds.RetryOnWeb(e.person(), press))
			require.True(t, e.waitForHub(func() bool { return e.state(press.ID) == proto.CommandFailed }, 30*time.Second))
			require.True(t, e.stored("note two"))
			require.False(t, e.stored("note three"))
			if stops {
				_, err = e.runs.StopHostedTask(t.Context(), e.rn.TenantID, e.fresh().TaskID)
				require.NoError(t, err)
				require.True(t, e.waitForHub(func() bool { return e.fresh().State == model.RunCleaned }, 40*time.Second))
				require.True(t, e.stored("note three"))
				return
			}
			press = e.web("")
			require.NoError(t, e.cmds.RetryOnWeb(e.person(), press))
			e.executed(press.ID)
			require.True(t, e.stored("note three"))
			e.finishes()
		})
	}
}

// The intervention can be appended after the loss reaches the hub.
// Subscribe from the cursor captured before checking for an earlier event.
func waitForIntervention(t *testing.T, log *agent.EventLog) {
	t.Helper()
	after := log.Last()
	if log.Seen(agent.EventIntervention) {
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	events, err := log.Follow(ctx, after)
	require.NoError(t, err)
	for ev := range events {
		if ev.Kind == agent.EventIntervention {
			return
		}
	}
	t.Fatal("missing intervention after the keeper was lost")
}
