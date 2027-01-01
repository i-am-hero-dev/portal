package storage

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

const (
	asksCollection = "orchestrator_asks"
	keepAsks       = 7 * 24 * time.Hour
)

var _ orchestrator.Asks = (*Asks)(nil)

// Asks implements orchestrator.Asks.
type Asks struct {
	asks, settings *mongo.Collection
	events         *Events
}

// NewAsks creates it.
func NewAsks(ses *mg.Session) *Asks {
	return &Asks{asks: ses.Collection(asksCollection), settings: ses.Collection("orchestrator_settings"), events: NewEvents(ses)}
}

// Using implements orchestrator.Asks.
func (s *Asks) Using(ctx context.Context, sessionID string) ([]model.Settings, error) {
	return find[model.Settings](ctx, s.settings, bson.D{{Key: opOr, Value: bson.A{
		bson.D{{Key: "sessions", Value: sessionID}}, bson.D{{Key: "reviewers", Value: sessionID}},
	}}}, fieldProject, "on", "onAt", fieldPaused, "goal", "sessions", "reviewers")
}

// Last implements orchestrator.Asks.
func (s *Asks) Last(ctx context.Context, sessionID string) (*model.Ask, error) {
	var a model.Ask
	err := s.asks.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldSession, Value: sessionID}})).Decode(&a)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil //nolint:nilnil // it never asked
	}
	if err != nil {
		return nil, fmt.Errorf("find a request for work: %w", err)
	}
	return &a, nil
}

// Told implements orchestrator.Asks.
func (s *Asks) Told(ctx context.Context, a *model.Ask) (bool, error) {
	return s.events.wasTold(ctx, a.ProjectID, model.EventAsks, a.SessionID, a.At)
}

// Refused implements orchestrator.Asks.
func (s *Asks) Refused(ctx context.Context, a *model.Ask) (bool, error) {
	refused, err := s.events.refusedWork(ctx, []string{a.SessionID})
	return slices.ContainsFunc(refused[a.SessionID], a.At.Before), err
}

// Got implements orchestrator.Asks.
func (s *Asks) Got(ctx context.Context, a *model.Ask, at time.Time) (int, error) {
	return s.events.gotSince(ctx, a.SessionID, a.At, at)
}

// Put implements orchestrator.Asks. It replaces only the ask that was read, so of two at
// the same moment one is stored and both get that one.
func (s *Asks) Put(ctx context.Context, old, a *model.Ask) (*model.Ask, error) {
	// First: an ask expires, and Paused has to know of it also after that.
	if err := s.events.wants(ctx, a.SessionID, a.At); err != nil {
		return nil, err
	}
	set := bson.D{{Key: fieldProject, Value: a.ProjectID}, {Key: "slots", Value: a.Slots}, {Key: "at", Value: a.At}}
	if old == nil {
		_, err := s.asks.InsertOne(ctx, mg.MustWithTenant(ctx, append(bson.D{{Key: fieldSession, Value: a.SessionID}}, set...)))
		if err == nil {
			return a, nil
		}
		if !mongo.IsDuplicateKeyError(err) {
			return nil, fmt.Errorf("store a request for work: %w", err)
		}
		return s.winner(ctx, a.SessionID)
	}
	res, err := s.asks.UpdateOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldSession, Value: a.SessionID}, {Key: "at", Value: old.At}, {Key: fieldProject, Value: old.ProjectID}}),
		bson.D{{Key: opSet, Value: set}})
	if err != nil {
		return nil, fmt.Errorf("replace a request for work: %w", err)
	}
	if res.MatchedCount == 0 {
		return s.winner(ctx, a.SessionID)
	}
	return a, nil
}

// winner is the ask that another call stored at the same moment.
func (s *Asks) winner(ctx context.Context, sessionID string) (*model.Ask, error) {
	a, err := s.Last(ctx, sessionID)
	if err == nil && a == nil {
		err = errors.New("a request for work went away while it was stored")
	}
	return a, err
}

// ofAsks: sessions that have room for more tasks and said so, with how many are still to
// come. iamhero may have given one of them a task since, right before this look too.
func (e *Events) ofAsks(ctx context.Context, q *orchestrator.EventQuery) ([]model.Event, error) {
	if len(q.Sessions) == 0 {
		return nil, nil
	}
	asks, err := find[model.Ask](ctx, e.asks, bson.D{
		{Key: fieldProject, Value: q.ProjectID}, {Key: fieldSession, Value: bson.D{{Key: opIn, Value: q.Sessions}}}, {Key: "at", Value: during(q)},
	}, fieldSession, "slots", "at")
	if err != nil || len(asks) == 0 {
		return nil, err
	}
	rows, err := e.sessionsOf(ctx, q.Sessions)
	if err != nil {
		return nil, err
	}
	var out []model.Event
	for i := range asks {
		a := &asks[i]
		if s := rows[a.SessionID]; s == nil || s.Closed {
			continue
		}
		got, err := e.gotSince(ctx, a.SessionID, a.At, q.Until)
		if err != nil {
			return nil, err
		}
		if left := a.Slots - got; left > 0 {
			out = append(out, model.Event{Kind: model.EventAsks, At: a.At, SessionID: a.SessionID, Slots: left})
		}
	}
	return out, nil
}

// gotSince counts the tasks that were assigned to the session after a moment and still
// are at another, and those it claimed or began after the first, of every project. A task
// that it had before is not new: a session that renews a claim is bound to that task again,
// and the claim keeps its time.
func (e *Events) gotSince(ctx context.Context, sessionID string, since, at time.Time) (int, error) {
	rows, err := e.sessionsOf(ctx, []string{sessionID})
	if err != nil {
		return 0, err
	}
	after, active := bson.D{{Key: "$gt", Value: since}}, bson.D{{Key: "$gt", Value: at}}
	tasks, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: "deletedAt", Value: nil}, {Key: opOr, Value: bson.A{
		bson.D{{Key: "assignment.sessionID", Value: sessionID}, {Key: "assignment.assignedAt", Value: after}, {Key: "assignment.expiresAt", Value: active}},
		bson.D{{Key: "claim.actorID", Value: bson.D{{Key: "$gt", Value: ""}}}, {Key: "claim.claimedAt", Value: after}},
	}}}, "assignment", "claim")
	if err != nil {
		return 0, err
	}
	had, err := find[eventmodel.Interval](ctx, e.intervals, bson.D{{Key: fieldSession, Value: sessionID}, noReview}, fieldTask, "from")
	if err != nil {
		return 0, err
	}
	got := map[bson.ObjectID]bool{}
	for i := range had {
		got[had[i].TaskID] = true
	}
	for i := range had {
		if !had[i].From.After(since) {
			delete(got, had[i].TaskID)
		}
	}
	s := rows[sessionID]
	for i := range tasks { // also one it had before: it came back from a review
		t := &tasks[i]
		handed := t.Assignment != nil && t.Assignment.SessionID == sessionID && t.Assignment.AssignedAt.After(since) && t.Assignment.ActiveAt(at)
		if handed || s != nil && t.Claim != nil && t.Claim.ClaimedAt.After(since) && s.Holds(t.Claim.ActorID) {
			got[t.ID] = true
		}
	}
	return len(got), nil
}
