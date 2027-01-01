package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// How long the records live unless the caller says otherwise. An assignment
// lasts as long as its message waits to be read; a review as long as a
// thorough one takes.
const (
	defaultAssignTTL = time.Hour
	defaultReviewTTL = 2 * time.Hour
	maxHandoffTTL    = model.MaxAssignmentTTL
	assignTries      = 3
)

// commitVerdicts reads the verdicts of a task and names the commit of one.
type commitVerdicts interface {
	task.ReviewVerdicts
	SetReviewSHA(ctx context.Context, id bson.ObjectID, sha string) error
}

// HandoffService implements task.Handoffs.
type HandoffService struct {
	storage   task.HandoffStorage
	verdicts  commitVerdicts
	publisher event.Publisher
	hold      task.MessageHold
	log       *zap.Logger
}

var _ task.Handoffs = (*HandoffService)(nil)

// NewHandoffService creates the service; all are required, hold only where tasks are assigned.
func NewHandoffService(s task.HandoffStorage, verdicts commitVerdicts, pub event.Publisher, hold task.MessageHold, log *zap.Logger) *HandoffService {
	return &HandoffService{storage: s, verdicts: verdicts, publisher: pub, hold: hold, log: log}
}

// Unassign implements task.Handoffs.
func (s *HandoffService) Unassign(ctx context.Context, t *model.Task, sessionID string, comment *bson.ObjectID) error {
	if !assignedTo(t, sessionID) {
		return notAssigned(t)
	}
	ok, err := s.storage.RefuseAssignment(ctx, t.ID, t.Assignment.ID, comment, utc.Now())
	return s.ended(ctx, t.ID, ok, err)
}

// Withdraw implements task.Handoffs.
func (s *HandoffService) Withdraw(ctx context.Context, t *model.Task, sessionID string) error {
	if !assignedTo(t, sessionID) {
		return notAssigned(t)
	}
	if now := utc.Now(); t.Assignment.ActiveAt(now) {
		ok, err := s.storage.ClearAssignment(ctx, t.ID, t.Assignment, model.EndWithdrawn, now)
		if err != nil || ok {
			return s.ended(ctx, t.ID, ok, err)
		}
		// Not written: it may have run out meanwhile, and is then judged as that.
		cur, err := s.storage.FindByID(ctx, t.ID)
		if err != nil {
			return err
		}
		if !sameRecords(t, cur) || cur.Assignment.ActiveAt(utc.Now()) {
			return task.ErrHandoffChanged
		}
		t = cur
	}
	// It ran out, so it has ended: nothing is written, but its message may still hold the task.
	return s.held(ctx, t, utc.Now())
}

// Decline implements task.Handoffs.
func (s *HandoffService) Decline(ctx context.Context, taskID bson.ObjectID, d *model.Decline) error {
	ok, err := s.storage.DeclineAssignment(ctx, taskID, d)
	return s.ended(ctx, taskID, ok, err)
}

func (s *HandoffService) ended(ctx context.Context, id bson.ObjectID, ok bool, err error) error {
	if err != nil {
		return err
	}
	if !ok {
		return task.ErrHandoffChanged
	}
	s.changed(ctx, id, "assignment ended")
	return nil
}

// CancelAssignment implements task.Handoffs.
func (s *HandoffService) CancelAssignment(ctx context.Context, taskID string, a *model.Assignment) error {
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return task.ErrTaskNotFound
	}
	ok, err := s.storage.DropAssignment(ctx, oid, a)
	if ok {
		s.changed(ctx, oid, "assignment not sent")
	}
	return err
}

func assignedTo(t *model.Task, sessionID string) bool {
	return t.Assignment != nil && t.Assignment.SessionID == strings.TrimSpace(sessionID)
}

func notAssigned(t *model.Task) error {
	if t.Assignment == nil {
		return task.ErrNotAssignedTo.Wrap(fmt.Errorf("%s has no assignment", t.Key))
	}
	return task.ErrNotAssignedTo.Wrap(fmt.Errorf("%s waits for session %s %q", t.Key, t.Assignment.SessionID, t.Assignment.Holder()))
}

// find loads the task by its hex id.
func (s *HandoffService) find(ctx context.Context, taskID string) (*model.Task, error) {
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	return s.storage.FindByID(ctx, oid)
}

// changed refreshes the open task pages. The record is stored already, so a
// failed read here only costs the live update.
func (s *HandoffService) changed(ctx context.Context, id bson.ObjectID, what string) {
	t, err := s.storage.FindByID(ctx, id)
	if err != nil {
		logctx.L(ctx, s.log).Warn("hand-off stored, page not refreshed", zap.String("task", id.Hex()), zap.Error(err))
		return
	}
	logctx.L(ctx, s.log).Info("task hand-off", zap.String("key", t.Key), zap.String("change", what))
	publishTaskEvent(ctx, s.publisher, s.log, "task.updated", tenant.MustGet(ctx), t, "head")
}

func handoffTTL(ttl, def time.Duration) (time.Duration, error) {
	if ttl == 0 {
		return def, nil
	}
	if ttl < time.Minute || ttl > maxHandoffTTL {
		return 0, task.ErrHandoffTTL
	}
	return ttl, nil
}

// cutName shortens a session's name, often its whole first prompt.
func cutName(name string) string {
	r := []rune(strings.TrimSpace(name))
	return string(r[:min(len(r), model.MaxHandoffName)])
}

func hourMinute(t time.Time) string { return t.UTC().Format("2006-01-02 15:04") }
