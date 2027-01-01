package service

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"golang.org/x/sync/errgroup"

	"iamhero.dev/internal/orchestrator"
)

// Form is what the settings page renders. State and sessions are read at once for the page budget,
// each with its own copy of the settings, so the choices of the shown copy decide the list.
func (s *Service) Form(ctx context.Context, projectID bson.ObjectID) (*orchestrator.State, []orchestrator.Session, error) {
	var st *orchestrator.State
	var open []orchestrator.Session
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) { st, err = s.State(gctx, projectID); return err })
	g.Go(func() (err error) { open, err = s.OpenSessions(gctx, projectID); return err })
	if err := g.Wait(); err != nil {
		return nil, nil, err
	}
	// an ended session is listed only while the shown settings choose it
	open = slices.DeleteFunc(slices.Clone(open), func(o orchestrator.Session) bool { return o.Ended && st.Settings.Use(o.ID) == "" })
	var missing []string
	for _, id := range slices.Concat(st.Settings.Sessions, st.Settings.Reviewers) {
		if !slices.ContainsFunc(open, func(o orchestrator.Session) bool { return o.ID == id }) {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return st, open, nil
	}
	late, err := s.cfg.Sessions.SessionsByID(ctx, projectID, missing)
	if err != nil {
		return nil, nil, err
	}
	return st, append(open, late...), nil
}
