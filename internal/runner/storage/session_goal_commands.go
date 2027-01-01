package storage

import (
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// goalFacts are the fields of the run that decide about its goal. They are
// read together with the outbox, and the outbox version guards both.
type goalFacts struct {
	Goal   *model.SessionGoal `bson:"goal"`
	Hosted struct {
		Goal struct {
			Version int64 `bson:"version"`
		} `bson:"goal"`
	} `bson:"hosted"`
	TakeOver bool `bson:"takeOverAfter"`
	Stopping bool `bson:"taskStop"`
}

// applyGoal answers what concerns only the goal. handled is false for every
// other request, which then goes the usual way.
func (b *sessionOutbox) applyGoal(q *proto.CommandRequest, f *goalFacts, now time.Time) (reply proto.CommandReply, changed, handled bool) {
	switch {
	case q.Op == proto.CommandReceipt && q.Kind == proto.CommandGoal:
		// A receipt of a version that was replaced meanwhile has no news.
		if c := b.Goal; c != nil && c.ID == q.ID && c.FinishedAt == nil && (q.State == proto.CommandExecuted || q.State == proto.CommandFailed) {
			finishCommand(c, now, q.State)
			return reply, true, true
		}
		return reply, false, true
	case q.Op == proto.CommandStart:
		reply, changed = b.startGoalTurn(q, f, now)
		return reply, changed, true
	case b.Closed || len(b.Items) == 0 || f.Goal == nil || q.Goal <= 0:
		return reply, false, false
	case q.Op == proto.CommandNext && f.Goal.Version > q.Goal:
		return b.handGoal(f.Goal, now)
	case q.Op == proto.CommandClose && b.wantsGoalTurn(f):
		b.Items = append(b.Items, proto.SessionCommand{
			ID: bson.NewObjectID().Hex(), Kind: proto.CommandGoalTurn, Keeper: b.keeper(), State: proto.CommandSending, QueuedAt: &now,
			Goal: &proto.SessionGoal{Version: f.Goal.Version, Text: f.Goal.Text}, Text: goalTurnText(f.Goal.Version),
		})
		return proto.CommandReply{Command: &b.Items[len(b.Items)-1], Grant: true}, true, true
	}
	return reply, false, false
}

// handGoal gives the runner the newest version. Versions in between are
// skipped. An unfinished one is offered again: setting it twice is harmless.
func (b *sessionOutbox) handGoal(g *model.SessionGoal, now time.Time) (reply proto.CommandReply, changed, handled bool) {
	if c := b.Goal; c != nil && c.Goal.Version == g.Version {
		if c.FinishedAt != nil {
			return reply, false, false // refused: not offered again
		}
		return proto.CommandReply{Command: c, Grant: true}, false, true
	}
	b.Goal = &proto.SessionCommand{
		ID: fmt.Sprintf("goal-%d", g.Version), Kind: proto.CommandGoal, Keeper: b.keeper(), State: proto.CommandSending, QueuedAt: &now,
		Goal: &proto.SessionGoal{Version: g.Version, Text: g.Text},
	}
	return proto.CommandReply{Command: b.Goal, Grant: true}, true, true
}

// wantsGoalTurn: the turn that just ended did not have the newest goal, and no
// turn was started for that version yet.
func (b *sessionOutbox) wantsGoalTurn(f *goalFacts) bool {
	v := f.Goal.Version
	if f.TakeOver || v <= f.Hosted.Goal.Version || f.Goal.TurnFor >= v || len(b.Items) >= 128 {
		return false
	}
	if c := b.Goal; c != nil && c.Goal.Version == v && c.State == proto.CommandFailed {
		return false // the session cannot take it
	}
	return b.goalTurns() < model.MaxGoalTurns
}

func (b *sessionOutbox) goalTurns() int {
	n := 0
	for i := range b.Items {
		if b.Items[i].Kind == proto.CommandGoalTurn {
			n++
		}
	}
	return n
}

// startGoalTurn settles an allowed turn that the agent does not have yet: it
// starts now, or it is cancelled because somebody asked for the session
// meanwhile or its task is closed (then the request has no goal any more). No
// grant: the runner sends nothing.
func (b *sessionOutbox) startGoalTurn(q *proto.CommandRequest, f *goalFacts, now time.Time) (reply proto.CommandReply, changed bool) {
	for i := range b.Items {
		c := &b.Items[i]
		if c.ID != q.ID || c.Kind != proto.CommandGoalTurn || c.Keeper != q.Keeper || c.State != proto.CommandSending || b.Closed {
			continue
		}
		if q.Goal <= 0 || f.TakeOver || f.Stopping {
			finishCommand(c, now, proto.CommandCancelled)
			return reply, true
		}
		return proto.CommandReply{Command: c, Grant: true}, true
	}
	return reply, false
}

// goalStartFence repeats, inside the write, that nobody asked for the session.
func goalStartFence() bson.D {
	return bson.D{
		{Key: fieldTaskStop, Value: bson.M{"$ne": true}},
		{Key: "takeOverAfter", Value: bson.M{"$ne": true}},
	}
}

// goalTurnFence repeats, inside the write, what must still hold for the turn.
func goalTurnFence(version int64) bson.D {
	return append(goalStartFence(),
		bson.E{Key: "goal.version", Value: version},
		bson.E{Key: "goal.turnFor", Value: bson.M{"$ne": version}})
}

func goalTurnText(version int64) string {
	return fmt.Sprintf("The goal of this session changed to version %d while you worked. Read the new goal, check what it changes for the work you have done, and finish what is missing. If nothing is missing, say so and stop.", version)
}
