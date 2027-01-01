package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/tenant"
)

var rollbackID = regexp.MustCompile(`^[A-Za-z0-9-]{0,64}$`)

// RolledBack is Deployed for a server that went back to an older commit. The
// commits it lost have to ship again, and they still have their reviews: without
// a hold the release that failed would be the next candidate. So the last of
// in.Off, the first commit after in.SHA, is held until a person clears it. held
// is in how many of the projects that commit is on hold now.
func (s *Service) RolledBack(ctx context.Context, in *release.Rollback) (projects, held int, err error) {
	if len(in.Off) == 0 || slices.ContainsFunc(in.Off, func(x string) bool { return !gitsha.Full(x) || x == in.SHA }) {
		return 0, 0, errx.Validation("rolled_back must be full commit shas other than sha")
	}
	if !rollbackID.MatchString(in.ID) {
		return 0, 0, errx.Validation("rollback_id is up to 64 letters, digits and -")
	}
	projects, err = s.production(ctx, in.Repo, in.SHA, func(projectID bson.ObjectID) error {
		on, e := s.holdRolledBack(ctx, projectID, in)
		if on {
			held++
		}
		return e
	})
	return projects, held, err
}

// holdRolledBack sets the hold of this rollback once and reports whether the
// commit is on hold. That production is in.SHA already says nothing: the marker
// of the deploy that failed may have been lost.
func (s *Service) holdRolledBack(ctx context.Context, projectID bson.ObjectID, in *release.Rollback) (bool, error) {
	first := in.Off[len(in.Off)-1]
	// Nothing tells it from the rollback that set an open hold. One with a key is of a check.
	if in.ID == "" {
		held, err := s.onHold(ctx, projectID, first, func(m *model.Mark) bool { return m.ByType == actor.TypeSystem && m.Key == "" })
		if err != nil || held {
			return held, err
		}
	}
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	err := s.cfg.Marks.Add(ctx, &model.Mark{
		ProjectID: projectID, Kind: model.KindHold, SHA: first, RollbackID: in.ID,
		Reason: fmt.Sprintf("production was rolled back from %s to %s: clear this when the fault is fixed", in.Off[0][:8], in.SHA[:8]),
		// By the system: an orchestrator run may end only what an agent set.
		ByID: who.ID, ByName: "rollback", ByType: actor.TypeSystem, At: s.now(),
	})
	if errors.Is(err, release.ErrRollbackKnown) { // somebody may have cleared it since
		return s.onHold(ctx, projectID, first, func(*model.Mark) bool { return true })
	}
	return err == nil, err
}

// onHold reports whether a hold that counts is in force on the commit.
func (s *Service) onHold(ctx context.Context, projectID bson.ObjectID, sha string, counts func(*model.Mark) bool) (bool, error) {
	open, err := s.cfg.Marks.Open(ctx, projectID, []string{sha})
	if err != nil {
		return false, err
	}
	for i := range open {
		if open[i].Kind == model.KindHold && counts(&open[i]) {
			return true, nil
		}
	}
	return false, nil
}
