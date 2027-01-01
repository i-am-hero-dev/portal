package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Assign implements task.Handoffs.
func (s *HandoffService) Assign(ctx context.Context, taskID string, in task.AssignInput) (*model.Assignment, error) {
	in.SessionID, in.Note = strings.TrimSpace(in.SessionID), strings.TrimSpace(in.Note)
	if in.SessionID == "" {
		return nil, task.ErrHandoffSession
	}
	if utf8.RuneCountInString(in.Note) > model.MaxHandoffNote {
		return nil, task.ErrHandoffText
	}
	ttl, err := handoffTTL(in.TTL, defaultAssignTTL)
	if err != nil {
		return nil, err
	}
	t, err := s.find(ctx, taskID)
	if err != nil {
		return nil, err
	}
	// Again while the records changed between the check of the hold and the write.
	for range assignTries {
		a, now, err := s.assignmentFor(ctx, t, &in, ttl)
		if err != nil {
			return nil, err
		}
		// A closed or claimed task is refused by the write, which names who has it.
		if !t.Assignment.ActiveAt(now) && !t.Claim.ActiveAt(now) && !model.IsClosed(t.Status) {
			if err = s.held(ctx, t, now); err != nil {
				return nil, err
			}
		}
		ok, err := s.storage.SetAssignment(ctx, t, a, in.When, now)
		if err != nil {
			return nil, err
		}
		if ok {
			s.changed(ctx, t.ID, "assigned")
			return a, nil
		}
		cur, err := s.storage.FindByID(ctx, t.ID)
		if err != nil {
			return nil, err
		}
		if sameRecords(t, cur) {
			return nil, whyNotAssigned(cur, &in, now)
		}
		t = cur
	}
	return nil, task.ErrHandoffChanged
}

// assignmentFor is the record that in makes of t, when t may be handed out at all.
func (s *HandoffService) assignmentFor(ctx context.Context, t *model.Task, in *task.AssignInput, ttl time.Duration) (*model.Assignment, time.Time, error) {
	who, now := actor.FromContext(ctx, tenant.MustGet(ctx)), utc.Now()
	// The session could not claim such a task, so it is not handed out.
	if model.IsParked(t.Status) {
		return nil, now, task.ErrSomedayClaim
	}
	if t.PRDReview.Awaiting(now) {
		return nil, now, task.ErrAwaitingReview
	}
	// Another text, or another answer about it, has nothing for this session to settle.
	if r := t.SentBackText(); in.Settle != nil && (r == nil || r.ID != *in.Settle) {
		return nil, now, task.ErrHandoffChanged
	}
	name := cutName(in.SessionName)
	if tid := tenant.MustGet(ctx); actor.OwnerOr(ctx, tid) != tid {
		name = "" // see Assignment.SessionName
	}
	a := &model.Assignment{
		ID: bson.NewObjectID(), SessionID: in.SessionID, SessionName: name, MessageID: in.MessageID, Note: in.Note, Settle: in.Settle,
		ByID: who.ID, ByName: who.Name, AssignedAt: now, ExpiresAt: now.Add(ttl),
	}
	return a, now, nil
}

// held refuses while the message of the newest end can still arrive.
func (s *HandoffService) held(ctx context.Context, t *model.Task, now time.Time) error {
	end := t.NewestEnd(now)
	if end == nil {
		return nil
	}
	if s.hold == nil {
		return errors.New("task hand-offs: built without the look at messages")
	}
	until, err := s.hold.Until(ctx, end)
	if err != nil || until.IsZero() {
		return err
	}
	return task.PendingMessage(end, until)
}

// sameRecords reports whether what a write of an assignment is conditional on is as it was.
func sameRecords(a, b *model.Task) bool {
	id := func(t *model.Task) (current, ended bson.ObjectID) {
		if t.Assignment != nil {
			current = t.Assignment.ID
		}
		if t.LastAssignmentEnd != nil {
			ended = t.LastAssignmentEnd.ID
		}
		return current, ended
	}
	a1, e1 := id(a)
	a2, e2 := id(b)
	return a1 == a2 && e1 == e2
}

// whyNotAssigned names what refused an assignment.
func whyNotAssigned(t *model.Task, in *task.AssignInput, now time.Time) error {
	switch {
	case model.IsClosed(t.Status):
		return task.ErrHandoffClosed
	case t.Claim.ActiveAt(now):
		return task.ErrTaskClaimed.Wrap(fmt.Errorf("%s holds it until %s UTC",
			agentFacingName(model.ClaimActorType(t.Claim.ActorType), t.Claim.ActorName, t.Claim.ActorID), hourMinute(t.Claim.ExpiresAt)))
	case t.Assignment.ActiveAt(now):
		return task.ErrAlreadyAssigned.Wrap(fmt.Errorf("it waits for session %s %q since %s UTC, until %s UTC",
			t.Assignment.SessionID, t.Assignment.Holder(), hourMinute(t.Assignment.AssignedAt), hourMinute(t.Assignment.ExpiresAt)))
	case in.Settle != nil && t.RefusedText(in.SessionID):
		return task.ErrSettleRefused
	}
	return task.ErrHandoffChanged
}
