package runnercli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/secretmark"
)

func accepted(seq int64, text string) agent.Event {
	return agent.Event{Seq: seq, Kind: agent.EventAccepted, Text: text}
}

func ended(seq int64) agent.Event {
	return agent.Event{Seq: seq, Kind: agent.EventTurnEnd, Turn: &agent.TurnResult{Text: "done"}}
}

// A runner that restarts replays events: the receipts of a turn stay as they were noted.
func TestNoteTurn_AReplayKeepsTheReceipts(t *testing.T) {
	both := []string{proto.TextID("a"), proto.TextID("b")}
	for name, tc := range map[string]struct {
		noted, replayed []agent.Event
		read            []string
		seq             int64
	}{
		"before the turn ended": {[]agent.Event{accepted(1, "a"), accepted(2, "b")},
			[]agent.Event{accepted(2, "[secret]")}, both, 0},
		"after the turn ended": {[]agent.Event{accepted(1, "a"), accepted(2, "b"), ended(3)},
			[]agent.Event{accepted(2, "b"), ended(3)}, both, 3},
		"an earlier turn, a later one running": {[]agent.Event{accepted(1, "old"), ended(2), accepted(3, "a"), accepted(4, "b")},
			[]agent.Event{accepted(1, "old"), ended(2)}, both, 0},
		"a note that had failed": {[]agent.Event{accepted(2, "b"), ended(3)},
			[]agent.Event{accepted(1, "a")}, []string{proto.TextID("b"), proto.TextID("a")}, 3},
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := eventPool(t, &eventHub{})
			f, _ := codexFollowed(t, nil)
			f.slot = p.newSlot(f.s) // as follow does
			for i := range tc.noted {
				require.NoError(t, p.noteTurn(f, &tc.noted[i]))
			}
			for range 2 { // a replay that is interrupted comes again
				for i := range tc.replayed {
					require.NoError(t, p.noteTurn(f, &tc.replayed[i]))
				}
			}
			turn, err := p.readTurn(f.run)
			require.NoError(t, err)
			assert.Equal(t, tc.read, turn.Read)
			assert.Equal(t, tc.seq, turn.Seq)
		})
	}
}

// A keeper replays with new numbers of the host: its sources say what was noted.
func TestNoteTurn_AReplayWithNewNumbersIsKnownByItsSource(t *testing.T) {
	p, _ := eventPool(t, &eventHub{})
	f, _ := codexFollowed(t, nil)
	f.slot = p.newSlot(f.s)
	from := func(ev agent.Event, source int64) *agent.Event {
		ev.Source = &agent.Source{Keeper: "k", Seq: source}
		return &ev
	}
	for _, ev := range []*agent.Event{from(accepted(1, "a"), 1), from(accepted(2, "b"), 2), from(ended(3), 3),
		from(accepted(1001, "b"), 2), from(ended(1002), 3)} {
		require.NoError(t, p.noteTurn(f, ev))
	}
	turn, err := p.readTurn(f.run)
	require.NoError(t, err)
	assert.Equal(t, []string{proto.TextID("a"), proto.TextID("b")}, turn.Read)
	assert.EqualValues(t, 3, turn.Seq, "the turn is not told a second time")

	require.NoError(t, p.noteTurn(f, from(accepted(1003, "next"), 4)))
	turn, err = p.readTurn(f.run)
	require.NoError(t, err)
	assert.Equal(t, []string{proto.TextID("next")}, turn.Read, "a new message begins a turn")
}

// Through the loop: command calls that are always due do not hold back the events.
func TestFollow_SlowCommandsDoNotStarveTheEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := &eventHub{reply: func(path string, _ []byte) any {
			if strings.HasSuffix(path, "/commands") {
				time.Sleep(6 * time.Second)
				return proto.CommandReply{}
			}
			return proto.ReportReply{State: model.RunRunning}
		}}
		p, stop := eventPool(t, hub)
		s := &talkingSession{events: make(chan agent.Event, 8)}
		p.follow(&followed{run: limitedRun, id: "session", epoch: 7, next: 1, s: s}, "")
		time.Sleep(3 * time.Second) // inside the first command call
		for seq := int64(1); seq <= 3; seq++ {
			s.events <- agent.Event{Seq: seq, Kind: agent.EventAccepted}
		}
		time.Sleep(time.Minute)
		assert.Equal(t, []int64{1, 2, 3}, hub.seen())
		stop()
	})
}

// A kept message is masked: its receipt is still that of the text the agent took.
func TestOpening_AMaskedMessageKeepsItsReceipt(t *testing.T) {
	p, _ := eventPool(t, &eventHub{})
	f, _ := codexFollowed(t, nil)
	f.slot = p.newSlot(f.s)
	pub, err := p.publisher(f)
	require.NoError(t, err)
	said := "the password is demo-password-123"
	pub.marks, err = secretmark.New("demo-password-123")
	require.NoError(t, err)
	require.NoError(t, p.keep(f, pub, []agent.Event{accepted(1, said)}, nil))
	kept, err := p.readKept(f.run)
	require.NoError(t, err)
	require.NotEqual(t, said, kept.Events[0].Text, "the kept text is masked")

	require.NoError(t, p.opening(context.WithoutCancel(t.Context()), f, pub))

	turn, err := p.readTurn(f.run)
	require.NoError(t, err)
	assert.Equal(t, []string{proto.TextID(said)}, turn.Read)
}

// Command calls that outlast the poll interval do not hold back the answer of an approval.
func TestMaintain_AnAnswerArrivesDuringASlowCommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := &eventHub{reply: func(path string, body []byte) any {
			if strings.HasSuffix(path, "/commands") {
				time.Sleep(6 * time.Second)
				return proto.CommandReply{}
			}
			var q proto.ApprovalExchange
			assert.NoError(t, json.Unmarshal(body, &q))
			reply := proto.ApprovalReply{}
			for _, v := range q.Pending {
				v.Decision = proto.Allow
				reply.Pending = append(reply.Pending, v)
			}
			return reply
		}}
		p, _ := eventPool(t, hub)
		s := &timedAnswerSession{approved: make(chan time.Time, 1)}
		f := &followed{run: limitedRun, id: "session", epoch: 7, s: s}
		f.slot = p.newSlot(s)
		relay := &approvalRelay{codex: true}
		for _, id := range []string{"req-1", "req-2"} {
			relay.observe(&agent.Event{Kind: agent.EventApproval, Approval: &agent.Approval{ID: id}})
		}
		began := now()
		_, _, _, err := p.maintain(proto.WithLeaseEpoch(t.Context(), 7), f, relay, false, 0, "")
		require.NoError(t, err)
		assert.LessOrEqual(t, (<-s.approved).Sub(began), 5*time.Second)
	})
}

// A poll that is always due and events that wait take turns, and the end of the runner
// goes before both.
func TestNextStep_APollAndEventsTakeTurns(t *testing.T) {
	poll := make(chan time.Time, 1)
	groups := make(chan []agent.Event, 1)
	due, taken := false, 0
	for range 4 {
		select {
		case poll <- time.Time{}:
		default: // the tick of the slow poll before is still pending
		}
		if len(groups) == 0 {
			groups <- []agent.Event{{Seq: 1}}
		}
		var batch []agent.Event
		var err error
		batch, due, err = nextStep(t.Context(), poll, groups, due)
		require.NoError(t, err)
		taken += len(batch)
	}
	assert.Equal(t, 2, taken)

	ended, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err := nextStep(ended, poll, groups, false)
	assert.ErrorIs(t, err, context.Canceled)
}
