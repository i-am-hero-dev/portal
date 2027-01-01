package taskread

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// Start records that sessionID reads the text of t. Refused for a
// task that could not be handed out anyway, and for one that the gate lets go.
func (s *Service) Start(ctx context.Context, t *model.Task, id bson.ObjectID, sessionID string, ttl time.Duration) (*model.Reading, error) {
	if err := refused(t); err != nil {
		return nil, err
	}
	needs, err := s.needs(ctx, t)
	if err != nil {
		return nil, err
	}
	if !needs {
		return nil, errx.Conflict(t.Key + " can be handed out without a review of its text: somebody worked on it already, its tier does not ask for one, or the orchestrator of the project is off")
	}
	return s.cfg.Readings.StartReading(ctx, t, id, sessionID, ttl)
}

// Cancel ends a reading that nobody does. noReader: it could not start, see
// task.Readings.EndReading.
func (s *Service) Cancel(ctx context.Context, t *model.Task, id bson.ObjectID, why string, noReader bool) error {
	return s.cfg.Readings.EndReading(ctx, t.ID, id, why, noReader)
}

// refused says why t could not be handed out whatever its text says: the same
// conditions as of an assignment. A task on hold can be handed out, to go around what
// it waits for, so it can be read as well.
func refused(t *model.Task) error {
	switch {
	case model.IsParked(t.Status):
		return errx.Conflict(t.Key + " is parked: its text is read when it can be worked on")
	case t.PRDReview.Awaiting(utc.Now()):
		return errx.Conflict(t.Key + " waits for the check against the PRD: its text is read after that")
	}
	return nil
}
