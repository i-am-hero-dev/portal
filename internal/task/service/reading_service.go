package service

import (
	"context"
	"fmt"
	"slices"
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

// ReadingService implements task.Readings.
type ReadingService struct {
	storage   task.ReadingStorage
	publisher event.Publisher
	log       *zap.Logger
}

var _ task.Readings = (*ReadingService)(nil)

// NewReadingService creates the service; all are required.
func NewReadingService(s task.ReadingStorage, pub event.Publisher, log *zap.Logger) *ReadingService {
	return &ReadingService{storage: s, publisher: pub, log: log}
}

// StartReading implements task.Readings.
func (s *ReadingService) StartReading(ctx context.Context, t *model.Task, id bson.ObjectID, sessionID string, ttl time.Duration) (*model.Reading, error) {
	ttl, err := handoffTTL(ttl, defaultReviewTTL)
	switch {
	case err != nil:
		return nil, err
	case sessionID == "":
		return nil, task.ErrHandoffSession
	case model.IsClosed(t.Status):
		return nil, task.ErrHandoffClosed
	case t.WorkedOnBefore():
		return nil, task.ErrReadingNotNeeded
	}
	now := utc.Now()
	r := &model.Reading{ID: id, Hash: t.TextHash(), Text: t.TextToRead(), SessionID: sessionID, StartedAt: now, ExpiresAt: now.Add(ttl)}
	t.Reading.Next(r)
	ok, err := s.storage.SetReading(ctx, t, r, now)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, s.whyNotRead(ctx, t.ID, r.Hash)
	}
	s.changed(ctx, t.ID)
	return r, nil
}

// whyNotRead names what refused a reading.
func (s *ReadingService) whyNotRead(ctx context.Context, id bson.ObjectID, hash string) error {
	t, err := s.storage.FindByID(ctx, id)
	switch {
	case err != nil:
		return err
	case model.IsClosed(t.Status):
		return task.ErrHandoffClosed
	case t.Reading == nil || t.Reading.Hash != hash:
		return task.ErrHandoffChanged
	case t.Reading.Outcome == "" && !t.Reading.ActiveAt(utc.Now()):
		return task.ErrHandoffChanged
	case t.Reading.Outcome == "":
		return task.ErrBeingRead.Wrap(fmt.Errorf("by session %s since %s UTC, until %s UTC", t.Reading.SessionID, hourMinute(t.Reading.StartedAt), hourMinute(t.Reading.ExpiresAt)))
	}
	return task.ErrReadAlready.Wrap(fmt.Errorf("the outcome is %s, see comment %s. A changed title, description or scenario is read again", t.Reading.Outcome, t.Reading.ID.Hex()))
}

// SaveAnswer implements task.Readings.
func (s *ReadingService) SaveAnswer(ctx context.Context, taskID, id bson.ObjectID, sessionID string, a *model.ReadingAnswer) (*model.Task, error) {
	if _, err := s.storage.SaveAnswer(ctx, taskID, id, sessionID, a); err != nil {
		return nil, err
	}
	t, err := s.storage.FindByID(ctx, taskID)
	if err != nil {
		return nil, err
	}
	r := t.Reading
	if r == nil || r.ID != id || r.SessionID != sessionID || r.Ended != "" {
		return nil, task.ErrReadingNotYours
	}
	said := r.Outcome
	if r.Answer != nil {
		said = r.Answer.Outcome
	}
	if said != a.Outcome {
		return nil, task.ErrReadingNotYours
	}
	return t, nil
}

// PublishAnswer implements task.Readings.
func (s *ReadingService) PublishAnswer(ctx context.Context, taskID, id bson.ObjectID) error {
	t, err := s.storage.FindByID(ctx, taskID)
	if err != nil {
		return err
	}
	r := t.Reading
	if r == nil || r.ID != id || r.Ended != "" || r.Outcome == "" && r.Answer == nil {
		return task.ErrReadingNotYours
	}
	if r.Outcome != "" {
		return nil
	}
	ok, err := s.storage.PublishAnswer(ctx, taskID, id, r.Answer.Outcome, utc.Now())
	if err != nil {
		return err
	}
	if ok {
		s.changed(ctx, taskID)
		return nil
	}
	if t, err = s.storage.FindByID(ctx, taskID); err != nil {
		return err
	}
	if t.Reading == nil || t.Reading.ID != id || t.Reading.Outcome == "" {
		return task.ErrReadingNotYours
	}
	return nil // another call published it at the same moment
}

// ExpireReading implements task.Readings.
func (s *ReadingService) ExpireReading(ctx context.Context, taskID, id bson.ObjectID) error {
	ok, err := s.storage.ExpireReading(ctx, taskID, id, utc.Now())
	if ok {
		s.changed(ctx, taskID)
	}
	return err
}

// EndReading implements task.Readings.
func (s *ReadingService) EndReading(ctx context.Context, taskID, id bson.ObjectID, why string, noReader bool) error {
	ok, err := s.storage.EndReading(ctx, taskID, id, why, noReader, utc.Now())
	if err != nil {
		return err
	}
	if ok {
		s.changed(ctx, taskID)
		return nil
	}
	t, err := s.storage.FindByID(ctx, taskID)
	if err == nil && t.Reading != nil && t.Reading.ID == id && t.Reading.Outcome != "" {
		return task.ErrReadAlready
	}
	return err // it is over already
}

// NoReader implements task.Readings.
func (s *ReadingService) NoReader(ctx context.Context, projectID bson.ObjectID) ([]model.Task, error) {
	all, err := s.storage.FindNoReader(ctx, projectID)
	return slices.DeleteFunc(all, func(t model.Task) bool { return t.WorkedOnBefore() }), err
}

// ReadBefore implements task.Readings.
func (s *ReadingService) ReadBefore(ctx context.Context, projectID bson.ObjectID) ([]model.Task, error) {
	return s.storage.FindReadBefore(ctx, projectID)
}

// SawReaders implements task.Readings.
func (s *ReadingService) SawReaders(ctx context.Context, t *model.Task, kinds []string, now time.Time) error {
	before := t.Reading.Readers
	if slices.Equal(before, kinds) {
		return nil
	}
	var at *time.Time
	if slices.ContainsFunc(kinds, func(k string) bool { return !slices.Contains(before, k) }) {
		at = &now
	}
	_, err := s.storage.SetReaders(ctx, t.ID, t.Reading.ID, kinds, at)
	return err
}

// HandedOut implements task.Readings.
func (s *ReadingService) HandedOut(ctx context.Context, taskID bson.ObjectID, skipped *model.ReadingSkip) error {
	_, err := s.storage.SetFirstHandOut(ctx, taskID, &model.HandedOut{At: utc.Now(), Skipped: skipped})
	return err
}

// changed refreshes the open task pages, as HandoffService.changed does.
func (s *ReadingService) changed(ctx context.Context, id bson.ObjectID) {
	t, err := s.storage.FindByID(ctx, id)
	if err != nil {
		logctx.L(ctx, s.log).Warn("reading stored, page not refreshed", zap.String("task", id.Hex()), zap.Error(err))
		return
	}
	publishTaskEvent(ctx, s.publisher, s.log, "task.updated", tenant.MustGet(ctx), t, "head")
}
