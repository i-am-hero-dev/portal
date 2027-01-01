package handout

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

func works(row *eventmodel.SessionRow) bool   { return !row.NoWork }
func reviews(row *eventmodel.SessionRow) bool { return !row.NoReview }

// Able implements orchestrator.HandOuts.
func (h *Hands) Able(ctx context.Context, projectID bson.ObjectID, sessions []string) ([]string, error) {
	return h.notWaiting(ctx, projectID, sessions, works)
}

// OpenReviewers implements orchestrator.HandOuts.
func (h *Hands) OpenReviewers(ctx context.Context, projectID bson.ObjectID, sessions []string) ([]string, error) {
	return h.open(ctx, projectID, sessions, reviews)
}

// AbleReviewers implements orchestrator.HandOuts.
func (h *Hands) AbleReviewers(ctx context.Context, projectID bson.ObjectID, sessions []string) ([]string, error) {
	return h.notWaiting(ctx, projectID, sessions, reviews)
}

// Open implements orchestrator.HandOuts.
func (h *Hands) Open(ctx context.Context, projectID bson.ObjectID, sessions []string) ([]string, error) {
	return h.open(ctx, projectID, sessions, works)
}

func (h *Hands) notWaiting(ctx context.Context, projectID bson.ObjectID, sessions []string, may func(*eventmodel.SessionRow) bool) ([]string, error) {
	if len(sessions) == 0 {
		return nil, nil
	}
	waits, err := h.Limits.LimitWaits(ctx)
	if err != nil {
		return nil, err
	}
	open, err := h.open(ctx, projectID, sessions, may)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(open, func(id string) bool {
		return slices.ContainsFunc(waits, func(r *runnermodel.Run) bool { return r.SessionID == id })
	}), nil
}

func (h *Hands) open(ctx context.Context, projectID bson.ObjectID, sessions []string, may func(*eventmodel.SessionRow) bool) ([]string, error) {
	open := map[string]bool{}
	var unread []error
	for _, id := range sessions {
		row, err := h.Sessions.GetSession(ctx, id)
		switch {
		case errors.Is(err, agentevent.ErrSessionNotFound):
			continue
		case err != nil:
			unread = append(unread, fmt.Errorf("read session %s: %w", id, err))
			continue
		case row.Closed, !row.GoneSince(utc.Now()).IsZero(): // whatever it worked in
			continue
		case !row.ProjectsKnown:
			unread = append(unread, errors.New("the project rules could not be read"))
			continue
		case !may(row):
			continue
		}
		open[id] = eventmodel.InProject(row.Projects, projectID)
	}
	return slices.DeleteFunc(slices.Clone(sessions), func(id string) bool { return !open[id] }), errors.Join(unread...)
}

// MayReview implements orchestrator.HandOuts.
func (h *Hands) MayReview(ctx context.Context, sessions []string) ([]string, error) {
	var may []string
	for _, id := range sessions {
		row, err := h.Sessions.GetSession(ctx, id)
		switch {
		case errors.Is(err, agentevent.ErrSessionNotFound): // nothing is known against it
		case err != nil:
			return nil, fmt.Errorf("read session %s: %w", id, err)
		case row.NoReview && !row.KeyUnknown:
			continue
		}
		may = append(may, id)
	}
	return may, nil
}
