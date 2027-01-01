package apps

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// projectSessions are the sessions of one project: the recent open ones and every chosen
// one, however many are newer and however old it is, so that all readers see the same.
type projectSessions struct {
	list     sessionLister
	settings chosenReader
}

func (p projectSessions) OpenSessions(ctx context.Context, projectID bson.ObjectID) ([]orchestrator.Session, error) {
	set, err := p.settings.Get(ctx, projectID)
	if err != nil {
		return nil, err
	}
	chosen := slices.Concat(set.Sessions, set.Reviewers)
	rows, err := p.list.ListSessionsWith(ctx, chosen)
	if err != nil {
		return nil, err
	}
	now := utc.Now()
	var out []orchestrator.Session
	for i := range rows {
		r := &rows[i]
		if !r.ProjectsKnown {
			return nil, errx.Conflict("the project rules could not be read; try again")
		}
		one := projectSession(r, projectID, now)
		if one.Ended && !slices.Contains(chosen, r.SessionID) {
			continue
		}
		out = append(out, one)
	}
	return out, nil
}

func (p projectSessions) Session(ctx context.Context, projectID bson.ObjectID, sessionID string) (*orchestrator.Session, error) {
	got, err := p.SessionsByID(ctx, projectID, []string{sessionID})
	if err != nil || len(got) == 0 {
		return nil, err
	}
	return &got[0], nil
}

func (p projectSessions) SessionsByID(ctx context.Context, projectID bson.ObjectID, ids []string) ([]orchestrator.Session, error) {
	rows, err := p.list.SessionsWithProjects(ctx, ids)
	if err != nil {
		return nil, err
	}
	now := utc.Now()
	out := make([]orchestrator.Session, 0, len(rows))
	for i := range rows {
		if !rows[i].ProjectsKnown {
			return nil, errx.Conflict("the project rules could not be read; try again")
		}
		out = append(out, projectSession(&rows[i], projectID, now))
	}
	return out, nil
}

func projectSession(r *eventmodel.SessionRow, projectID bson.ObjectID, now time.Time) orchestrator.Session {
	return orchestrator.Session{
		ID: r.SessionID, Name: r.DisplayName(), Machine: r.Machine, GoneSince: r.GoneSince(now),
		Ended:   r.Closed || !eventmodel.InProject(r.Projects, projectID),
		KeyRole: r.KeyRole, NoWork: r.NoWork, NoReview: r.NoReview, KeyUnknown: r.KeyUnknown,
	}
}
