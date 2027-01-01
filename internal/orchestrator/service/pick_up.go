package service

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/sessionrelay"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// pickedUpBy is who the log of the settings names for a session nobody chose.
const pickedUpBy = "iamhero"

// errUnresolved keeps a session pending until it is known what its key allows.
var errUnresolved = errors.New("what the key of the session allows is not known yet")

// PickUp gives a session that its person has just opened in the project's folder
// its first use, so that it does not stay idle until somebody chooses it. It is
// called once for each session: what the owner sets after that stays. A paused
// orchestrator picks up too, one that is off does not.
func (s *Service) PickUp(ctx context.Context, projectID bson.ObjectID, sessionID string) error {
	var err error = orchestrator.ErrChanged
	for i := 0; i < pauseTries && errors.Is(err, orchestrator.ErrChanged); i++ {
		err = s.giveFirstUse(ctx, projectID, sessionID)
	}
	return err
}

func (s *Service) giveFirstUse(ctx context.Context, projectID bson.ObjectID, sessionID string) error {
	old, err := s.cfg.Store.Get(ctx, projectID)
	if err != nil {
		return err
	}
	owner := old.OwnerID
	if owner == "" {
		owner = tenant.MustGet(ctx)
	}
	if !old.On || old.Use(sessionID) != "" || slices.Contains(old.TakenOut, sessionID) || mg.OwnerOf(ctx) != owner {
		return nil // the sessions of another member are not the owner's to hand out
	}
	use, err := s.firstUse(ctx, owner, sessionID)
	if err != nil || use == "" {
		return err
	}
	one, err := s.cfg.Sessions.Session(ctx, projectID, sessionID)
	switch {
	case err != nil:
		return err
	case one == nil || one.KeyUnknown:
		return errUnresolved // only a key that is known to allow it
	case one.Refuses(use):
		return nil
	}
	set, dropped, err := s.withRoom(ctx, old)
	if err != nil {
		return err
	}
	if len(set.Sessions)+len(set.Reviewers) >= model.MaxSessions {
		logctx.L(ctx, s.cfg.Logger).Info("orchestrator: no room for a new session", zap.String("project_id", projectID.Hex()), zap.String("session", sessionID))
		return nil
	}
	says := "gets tasks"
	if use == model.UseReviews {
		says = "only reviews"
		set.Reviewers = append(set.Reviewers, sessionID)
	} else {
		set.Sessions = append(set.Sessions, sessionID)
	}
	what := []string{"new session picked up: " + says + " (" + model.ShortSession(sessionID) + ")"}
	if dropped > 0 {
		what = append(what, "ended sessions taken off the list: "+strconv.Itoa(dropped))
	}
	now := s.now()
	how := &orchestrator.Saving{At: now, Change: &model.Change{At: now, By: pickedUpBy, What: what}}
	if err = s.cfg.Store.Save(ctx, set, how); err != nil {
		return err
	}
	logctx.L(ctx, s.cfg.Logger).Info("orchestrator: new session picked up", zap.String("project_id", projectID.Hex()), zap.String("session", sessionID), zap.String("use", use))
	s.changed(ctx, projectID)
	s.nudge(ctx, projectID, nil)
	return nil
}

// firstUse: Claude does the work. Codex reviews it, unless a computer of the owner
// hosts Codex for that: then an open Codex session is for the owner to choose, as
// one of any other program is.
func (s *Service) firstUse(ctx context.Context, owner, sessionID string) (string, error) {
	switch {
	case strings.HasPrefix(sessionID, sessionrelay.PiPrefix):
		return "", nil
	case !strings.HasPrefix(sessionID, sessionrelay.CodexPrefix):
		return model.UseTasks, nil
	case s.cfg.Hosted == nil:
		return model.UseReviews, nil
	}
	hosted, err := s.cfg.Hosted(actor.WithOwner(ctx, owner))
	if err != nil || hosted {
		return "", err
	}
	return model.UseReviews, nil
}

// withRoom is a copy of the settings. When the list is full, the sessions that are
// not open any more leave it, or new ones would find no place after some days.
func (s *Service) withRoom(ctx context.Context, old *model.Settings) (*model.Settings, int, error) {
	set := *old
	set.Sessions, set.Reviewers = slices.Clone(old.Sessions), slices.Clone(old.Reviewers)
	set.WokenAt = time.Time{} // Save stores one only for a new step of the owner
	if set.OnAt.IsZero() {
		set.OnAt = old.UpdatedAt // it was on before iamhero kept that
	}
	before := len(set.Sessions) + len(set.Reviewers)
	if before < model.MaxSessions {
		return &set, 0, nil
	}
	open, err := s.cfg.Sessions.OpenSessions(ctx, old.ProjectID)
	if err != nil {
		return nil, 0, err
	}
	ended := func(id string) bool {
		return !slices.ContainsFunc(open, func(o orchestrator.Session) bool { return o.ID == id && !o.Forgotten(s.cfg.Now()) })
	}
	set.Sessions, set.Reviewers = slices.DeleteFunc(set.Sessions, ended), slices.DeleteFunc(set.Reviewers, ended)
	return &set, before - len(set.Sessions) - len(set.Reviewers), nil
}
