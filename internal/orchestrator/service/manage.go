package service

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/project"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// Manage changes some of the settings and returns what changed, in words; nothing
// when they were like that already. It never raises a limit of the day. The caller
// checks that the key may do it (orchestrator:manage). The runs stay with the
// person they were with.
func (s *Service) Manage(ctx context.Context, projectID bson.ObjectID, p *orchestrator.Patch) ([]string, error) {
	old, err := s.cfg.Store.Get(ctx, projectID)
	if err != nil {
		return nil, err
	}
	in, err := patched(old, p)
	if err != nil {
		return nil, err
	}
	set, err := s.next(ctx, old, in)
	if err != nil {
		return nil, err
	}
	if p.Paused != nil {
		if !set.On {
			return nil, orchestrator.ErrOff
		}
		if set.Paused = *p.Paused; old.Paused && !set.Paused && set.WokenAt.IsZero() {
			set.WokenAt, set.WokenBy = s.now(), model.EventResumed
		}
	}
	if set.OwnerID == "" {
		set.OwnerID = actor.OwnerOr(ctx, tenant.MustGet(ctx))
	}
	what := old.Diff(set)
	if len(what) == 0 {
		return nil, nil
	}
	how := &orchestrator.Saving{TellAgain: tellAgain(old, set), At: s.now(), Paused: true, Change: s.change(ctx, what, p.Session)}
	if err = s.cfg.Store.Save(ctx, set, how); err != nil {
		return nil, err
	}
	logctx.L(ctx, s.cfg.Logger).Info("orchestrator settings changed by a key", zap.String("project_id", projectID.Hex()), zap.String("by", how.Change.ByID), zap.Strings("what", what))
	s.changed(ctx, projectID)
	s.nudge(ctx, projectID, nil)
	return what, nil
}

// patched is the whole input after the change.
func patched(old *model.Settings, p *orchestrator.Patch) (*Input, error) {
	in := &Input{
		On: value(p.On, old.On), Goal: value(p.Goal, old.Goal), HandOut: old.HandOut, Executors: value(p.Executors, old.Executors), Heartbeat: value(p.Heartbeat, old.Heartbeat),
		DailyUSD: value(p.DailyUSD, old.DailyUSD), ReviewUSD: old.ReviewUSD, Sessions: slices.Clone(old.Sessions), Reviewers: slices.Clone(old.Reviewers),
	}
	if in.DailyUSD > old.DailyUSD {
		return nil, orchestrator.ErrRaise
	}
	if p.ReviewUSD != nil {
		switch {
		case old.ReviewUSD == nil:
			return nil, orchestrator.ErrSplit
		case *p.ReviewUSD > *old.ReviewUSD:
			return nil, orchestrator.ErrRaise
		}
		in.ReviewUSD = p.ReviewUSD
	}
	named := map[string]bool{}
	for _, u := range p.Uses {
		if u.ID == "" || named[u.ID] {
			return nil, errx.Validation("name each session once, with its session_id")
		}
		named[u.ID] = true
		if old.Use(u.ID) == u.Use {
			continue // it keeps its place in the list
		}
		is := func(id string) bool { return id == u.ID }
		in.Sessions, in.Reviewers = slices.DeleteFunc(in.Sessions, is), slices.DeleteFunc(in.Reviewers, is)
		switch u.Use {
		case "":
		case model.UseTasks:
			in.Sessions = append(in.Sessions, u.ID)
		case model.UseReviews:
			in.Reviewers = append(in.Reviewers, u.ID)
		default:
			return nil, errx.Validation("a session is for " + model.UseTasks + " or " + model.UseReviews)
		}
	}
	return in, nil
}

func value[T any](p *T, old T) T {
	if p == nil {
		return old
	}
	return *p
}

// change is the entry for the log, nil when nothing changed.
func (s *Service) change(ctx context.Context, what []string, session string) *model.Change {
	if len(what) == 0 {
		return nil
	}
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	c := &model.Change{At: s.now(), ByID: who.ID, Session: session, What: what}
	if !project.IsOwnerSession(ctx) {
		c.By = who.Name
	}
	return c
}
