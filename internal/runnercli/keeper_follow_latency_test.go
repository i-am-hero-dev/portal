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
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

type timedAnswerSession struct {
	askingSession
	approved chan time.Time
}

// Two requests are open; the second one's event is in the batch that is being sent.
func (*timedAnswerSession) Pending() []agent.Approval {
	return []agent.Approval{{ID: "req-1", Tool: "Bash"}, {ID: "req-2", Tool: "Bash"}}
}

func (s *timedAnswerSession) Approve(_ context.Context, id string, _ agent.Decision) error {
	if id != "req-1" {
		return nil
	}
	select {
	case s.approved <- now():
	default: // asked again while it stays pending
	}
	return nil
}

// An answer of the owner reaches the agent within 5 s while a long batch is on its way.
func TestFollow_AnAnswerArrivesDuringALongSend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := &eventHub{events: func(context.Context) int {
			time.Sleep(4 * time.Second) // each request is healthy, three take 12 s
			return 0
		}}
		hub.reply = func(_ string, body []byte) any {
			var q proto.ApprovalExchange
			assert.NoError(t, json.Unmarshal(body, &q))
			reply := proto.ApprovalReply{}
			for _, v := range q.Pending {
				v.Decision = proto.Allow
				reply.Pending = append(reply.Pending, v)
			}
			return reply
		}
		p, _ := eventPool(t, hub)
		s := &timedAnswerSession{approved: make(chan time.Time, 1)}
		f := &followed{run: limitedRun, id: "session", epoch: 7, s: s}
		relay := &approvalRelay{codex: true}
		relay.observe(&agent.Event{Kind: agent.EventApproval, Approval: &agent.Approval{ID: "req-1"}})
		events := make([]agent.Event, 2*proto.MaxSessionEvents+1)
		for i := range events {
			events[i] = agent.Event{Seq: int64(i + 1), Kind: agent.EventText}
		}
		events[len(events)-1] = agent.Event{Seq: int64(len(events)), Kind: agent.EventApproval, Approval: &agent.Approval{ID: "req-2", Tool: "Bash"}}
		pub := &KeeperPublisher{hub: p.hub, run: f.run, session: f.id, epoch: f.epoch, log: zap.NewNop()}
		began := now()
		require.NoError(t, p.publishServing(proto.WithLeaseEpoch(t.Context(), 7), f, relay, pub, events))
		assert.Equal(t, 12*time.Second, now().Sub(began))
		assert.LessOrEqual(t, (<-s.approved).Sub(began), 5*time.Second)
		assert.Len(t, hub.seen(), len(events))
	})
}

type timedStopSession struct {
	talkingSession
	stopped chan time.Time
}

func (s *timedStopSession) Stop(context.Context) error {
	s.stopped <- now()
	return nil
}

// A Stop that the owner asks for just after a heartbeat reaches a followed session and a
// held one within 5 s, with the runner's own timing.
func TestFollow_AStopArrivesWithinFiveSeconds(t *testing.T) {
	for name, issue := range map[string]string{"followed": "", "held": model.KeeperLost} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var asked, beaten time.Time
				hub := &eventHub{}
				hub.reply = func(path string, body []byte) any {
					var q proto.Report
					assert.NoError(t, json.Unmarshal(body, &q))
					if !strings.HasSuffix(path, "/report") {
						return proto.ReportReply{State: model.RunRunning}
					}
					if beaten.IsZero() {
						beaten = now()
						asked = beaten.Add(time.Millisecond)
					}
					return proto.ReportReply{State: model.RunRunning, Cancel: !asked.IsZero() && !now().Before(asked)}
				}
				p, stop := eventPool(t, hub)
				s := &timedStopSession{talkingSession: talkingSession{events: make(chan agent.Event)}, stopped: make(chan time.Time, 1)}
				p.follow(&followed{run: limitedRun, id: "session", epoch: 7, next: 1, s: s}, issue)
				assert.LessOrEqual(t, (<-s.stopped).Sub(asked), 5*time.Second)
				stop()
			})
		})
	}
}

// The same busy minute of a followed session, all requests counted: with one request for
// each event it was over 750, now it is less than half.
func TestFollow_AMinuteTakesHalfTheRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const events = 720 // twelve a second
		hub := &eventHub{}
		p, stop := eventPool(t, hub)
		s := &talkingSession{events: make(chan agent.Event)}
		p.follow(&followed{run: limitedRun, id: "session", epoch: 7, next: 1, s: s}, "")
		kinds := []agent.EventKind{agent.EventText, agent.EventToolUse, agent.EventToolResult}
		for seq := int64(1); seq <= events; seq++ {
			time.Sleep(time.Minute / events)
			s.events <- agent.Event{Seq: seq, Kind: kinds[seq%3]}
		}
		time.Sleep(gatherFor)
		synctest.Wait()
		stored := hub.seen()
		hub.mu.Lock()
		total := 0
		for _, n := range hub.calls {
			total += n
		}
		posts, beats := hub.calls["events"], hub.calls["report"]
		hub.mu.Unlock()
		stop()
		require.Len(t, stored, events)
		for i, seq := range stored {
			require.EqualValues(t, i+1, seq)
		}
		// Before: one request for each event and a heartbeat every beatEvery; the rest is the same.
		before := total - posts - beats + events + int(time.Minute/p.beatEvery())
		assert.LessOrEqual(t, total, before/2, "%d of %d", total, before)
		t.Log(hub.calls)
	})
}
