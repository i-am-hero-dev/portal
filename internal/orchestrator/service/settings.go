package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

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

// Input is what the owner sets.
type Input struct {
	On        bool
	Goal      string
	HandOut   string   // model.HandOutAll, HandOutGoal or HandOutOff
	Sessions  []string // may get tasks
	Reviewers []string // only review
	Executors int
	DailyUSD  float64
	ReviewUSD *float64 // nil: the reviews count against DailyUSD
	Heartbeat int
	// Version is the one the form was filled from; nil: the one stored now.
	Version *int64
}

// pauseTries is how often a pause is tried again over a change made meanwhile.
const pauseTries = 5

// owner returns the id of the person in the web session; a token or a job is
// refused.
func owner(ctx context.Context) (string, error) {
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	if who.Type != actor.TypeUser || !project.IsOwnerSession(ctx) {
		return "", orchestrator.ErrOwnerOnly
	}
	return who.ID, nil
}

// Save checks and stores the settings. Owner only.
func (s *Service) Save(ctx context.Context, projectID bson.ObjectID, in *Input) error {
	who, err := owner(ctx)
	if err != nil {
		return err
	}
	old, err := s.cfg.Store.Get(ctx, projectID)
	if err != nil {
		return err
	}
	if in.Version != nil && *in.Version != old.Version {
		return orchestrator.ErrChanged
	}
	set, err := s.next(ctx, old, in)
	if err != nil {
		return err
	}
	set.OwnerID = who
	how := &orchestrator.Saving{TellAgain: tellAgain(old, set), At: s.now(), Change: s.change(ctx, old.Diff(set), "")}
	if err = s.cfg.Store.Save(ctx, set, how); err != nil {
		return err
	}
	logctx.L(ctx, s.cfg.Logger).Info("orchestrator settings saved", zap.String("project_id", projectID.Hex()), zap.Bool("on", set.On))
	s.changed(ctx, projectID)
	s.nudge(ctx, projectID, nil)
	return nil
}

// next checks what is asked for and returns the settings that follow the old
// ones. The pause stays.
func (s *Service) next(ctx context.Context, old *model.Settings, in *Input) (*model.Settings, error) {
	in.Goal = strings.ToUpper(strings.TrimSpace(in.Goal))
	if err := checkNumbers(in); err != nil {
		return nil, err
	}
	if err := s.checkGoal(ctx, old.ProjectID, in); err != nil {
		return nil, err
	}
	if err := s.checkSessions(ctx, old.ProjectID, slices.Concat(old.Sessions, old.Reviewers), in); err != nil {
		return nil, err
	}
	set := &model.Settings{
		ProjectID: old.ProjectID, On: in.On, Paused: old.Paused, Goal: in.Goal, HandOut: in.HandOut, Sessions: in.Sessions, Reviewers: in.Reviewers, Executors: in.Executors,
		DailyUSD: in.DailyUSD, ReviewUSD: in.ReviewUSD, Heartbeat: in.Heartbeat, OwnerID: old.OwnerID, Version: old.Version,
		TakenOut: takenOut(old, in),
	}
	if set.On && old.On {
		if set.OnAt = old.OnAt; set.OnAt.IsZero() {
			set.OnAt = old.UpdatedAt // it was on before iamhero kept that
		}
	}
	switch now := s.now(); {
	case !in.On:
	case !old.On:
		set.OnAt, set.WokenAt, set.WokenBy = now, now, model.EventOn
	case in.Goal != old.Goal:
		set.WokenAt, set.WokenBy = now, model.EventGoal
	}
	return set, nil
}

func checkNumbers(in *Input) error {
	switch {
	case in.HandOut != model.HandOutAll && in.HandOut != model.HandOutGoal && in.HandOut != model.HandOutOff:
		return errx.Validation("unknown choice for the tasks that nobody has: load the page again").On("hand_out")
	case in.Executors < 1 || in.Executors > model.MaxExecutors:
		return errx.Validation(fmt.Sprintf("live executors must be from 1 to %d", model.MaxExecutors)).On("executors")
	case in.Heartbeat < model.MinHeartbeat || in.Heartbeat > model.MaxHeartbeat:
		return errx.Validation(fmt.Sprintf("the heartbeat must be from %d to %d minutes", model.MinHeartbeat, model.MaxHeartbeat)).On("heartbeat")
	case math.IsNaN(in.DailyUSD) || in.DailyUSD < 0 || in.DailyUSD > model.MaxDailyUSD:
		return errx.Validation(fmt.Sprintf("the daily limit must be from 0 to %d USD", model.MaxDailyUSD)).On("daily")
	case in.ReviewUSD != nil && (math.IsNaN(*in.ReviewUSD) || *in.ReviewUSD <= 0 || *in.ReviewUSD > model.MaxDailyUSD):
		return errx.Validation(fmt.Sprintf("the daily limit of reviews must be above 0 and at most %d USD; leave it empty for one limit for all", model.MaxDailyUSD)).On("reviews_daily")
	case in.On && in.DailyUSD == 0:
		return errx.Validation("set a daily limit above 0 USD to turn the orchestrator on").On("daily")
	case in.On && in.Goal == "":
		return errx.Validation("name the goal task to turn the orchestrator on").On("goal")
	case len(in.Sessions)+len(in.Reviewers) > model.MaxSessions:
		return errx.Validation(fmt.Sprintf("choose at most %d sessions", model.MaxSessions))
	}
	return nil
}

func (s *Service) checkGoal(ctx context.Context, projectID bson.ObjectID, in *Input) error {
	if in.Goal == "" {
		return nil
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.Goal)
	var xe *errx.Error
	if errors.As(err, &xe) && (xe.Kind() == errx.KindNotFound || xe.Kind() == errx.KindValidation) || err == nil && t.ProjectID != projectID {
		return errx.Validation("this project has no task " + in.Goal).On("goal")
	}
	if err != nil {
		return err
	}
	in.Goal = t.Key // an id finds a task too; the key is what is kept
	return nil
}

// OpenSessions are the sessions the owner can choose from.
func (s *Service) OpenSessions(ctx context.Context, projectID bson.ObjectID) ([]orchestrator.Session, error) {
	return s.cfg.Sessions.OpenSessions(ctx, projectID)
}

// checkSessions accepts the open sessions of the project and the ones that are
// stored: a session that ended meanwhile must not block a save.
func (s *Service) checkSessions(ctx context.Context, projectID bson.ObjectID, stored []string, in *Input) error {
	chosen := slices.Concat(in.Sessions, in.Reviewers)
	if len(chosen) == 0 {
		in.Sessions, in.Reviewers = []string{}, []string{}
		return nil
	}
	open, err := s.cfg.Sessions.OpenSessions(ctx, projectID)
	if err != nil {
		return err
	}
	for _, id := range chosen {
		if !slices.ContainsFunc(open, func(o orchestrator.Session) bool { return o.ID == id }) && !slices.Contains(stored, id) {
			return errx.Validation("a chosen session is not open in this project any more: load the page again")
		}
		if slices.Contains(in.Sessions, id) && slices.Contains(in.Reviewers, id) {
			return errx.Validation("a session either gets tasks or only reviews, not both")
		}
	}
	// A form or a patch that is older than what the key is known to allow stores no such choice.
	refused := func(use string) func(string) bool {
		return func(id string) bool {
			return slices.ContainsFunc(open, func(o orchestrator.Session) bool { return o.ID == id && o.Refuses(use) })
		}
	}
	in.Sessions = once(slices.DeleteFunc(in.Sessions, refused(model.UseTasks)))
	in.Reviewers = once(slices.DeleteFunc(in.Reviewers, refused(model.UseReviews)))
	return nil
}

// once drops repeated ids and keeps the order.
func once(ids []string) []string {
	out := []string{}
	for _, id := range ids {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// SetPaused stops new runs, or lets them start again. Owner only.
func (s *Service) SetPaused(ctx context.Context, projectID bson.ObjectID, paused bool) error {
	if _, err := owner(ctx); err != nil {
		return err
	}
	var err error = orchestrator.ErrChanged
	for i := 0; i < pauseTries && errors.Is(err, orchestrator.ErrChanged); i++ {
		err = s.storePause(ctx, projectID, paused)
	}
	if err != nil {
		return err
	}
	logctx.L(ctx, s.cfg.Logger).Info("orchestrator pause", zap.String("project_id", projectID.Hex()), zap.Bool("paused", paused))
	s.changed(ctx, projectID)
	s.nudge(ctx, projectID, nil)
	return nil
}

// storePause stores the pause over the settings as they are now.
func (s *Service) storePause(ctx context.Context, projectID bson.ObjectID, paused bool) error {
	old, err := s.cfg.Store.Get(ctx, projectID)
	if err != nil {
		return err
	}
	if !old.On {
		return orchestrator.ErrOff
	}
	if old.Paused == paused {
		return nil
	}
	now := *old
	now.Paused = paused
	return s.cfg.Store.SetPaused(ctx, old, paused, s.change(ctx, old.Diff(&now), ""))
}

// nudge has the project looked at now: a changed limit or heartbeat counts at once.
// The look also sends the notices that could not be written here.
func (s *Service) nudge(ctx context.Context, projectID bson.ObjectID, unsent []orchestrator.BudgetNotice) {
	if s.cfg.Wake != nil {
		s.cfg.Wake(ctx, projectID, unsent)
	}
}

func (s *Service) changed(ctx context.Context, projectID bson.ObjectID) {
	if s.cfg.Changed != nil {
		s.cfg.Changed(ctx, tenant.MustGet(ctx), projectID)
	}
}
