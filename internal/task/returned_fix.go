package task

import (
	"context"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// raceMargin is how long after a move back a comment can still have raced with it. A later one
// comes with its own move to review, which the hand-over gates judge.
const raceMargin = time.Minute

// fixedSince reports whether the back on sha stands no longer because a fix or an ok of it
// was stored. GitHub is asked only when a comment claims one.
func (g *BackGate) fixedSince(ctx context.Context, t *model.Task, move *model.StatusChange, openOnly bool) (bool, error) {
	sha, until := move.SentBackAt, move.ChangedAt.Add(raceMargin)
	comments, err := g.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return false, fmt.Errorf("read the reviews of %s: %w", t.Key, err)
	}
	if !model.FixHandedOver(comments, sha, nil, until) {
		return false, nil
	}
	var heads map[bson.ObjectID]model.PullHeads
	if g.Heads != nil {
		if heads, err = g.Heads.OpenHeads(ctx, []bson.ObjectID{t.ID}); err != nil {
			return false, fmt.Errorf("read the pull requests of %s: %w", t.Key, err)
		}
	}
	// One read of each for both rules.
	once := BackGate{Comments: readComments(comments), History: g.History}
	if g.Heads != nil {
		once.Heads = readHeads(heads)
	}
	back, _, err := once.unfixed(ctx, t, nil, openOnly)
	return err == nil && back == nil && model.FixHandedOver(comments, sha, heads[t.ID].Last, until), err
}

type (
	readComments []*model.Comment
	readHeads    map[bson.ObjectID]model.PullHeads
)

func (c readComments) ListByTask(context.Context, string) ([]*model.Comment, error) { return c, nil }

func (h readHeads) OpenHeads(context.Context, []bson.ObjectID) (map[bson.ObjectID]model.PullHeads, error) {
	return h, nil
}

// handOver is when the task was last put in review, by anybody or by the sweep that took a
// move back, and whether somebody who is no agent handed it over then. Zero: nothing to judge.
func handOver(t *model.Task) (at time.Time, openOnly bool) {
	at = t.HandedToReview()
	if n := len(t.StatusHistory); at.IsZero() && t.Status == model.StatusReview && n > 0 && t.StatusHistory[n-1].ChangedBy == ReturnActorID {
		at = t.StatusHistory[n-1].ChangedAt
	}
	return at, byNoAgent(t)
}

// byNoAgent: the newest move to review that the sweep did not make is not one of an agent.
func byNoAgent(t *model.Task) bool {
	for _, c := range slices.Backward(t.StatusHistory) {
		if c.To == model.StatusReview && c.ChangedBy != ReturnActorID {
			return c.ActorType != string(actor.TypeAgent)
		}
	}
	return false
}
