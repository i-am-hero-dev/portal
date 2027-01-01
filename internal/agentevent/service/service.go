// Package service implements agentevent.Service: it turns raw hook events
// into stored events plus a session-to-task binding.
package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mcptool"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var _ agentevent.Service = (*Service)(nil)

// Config holds the dependencies of Service.
type Config struct {
	Storage agentevent.Storage
	Tasks   agentevent.TaskResolver
	// Renewer extends the claim of the bound task on every event. Optional:
	// nil disables auto-renew (agents then renew with claim_task).
	Renewer agentevent.ClaimRenewer
	// Releaser ends the claims of a session that is over. Optional: with nil
	// they run out.
	Releaser agentevent.ClaimReleaser
	// Intervals records which task a session worked on and when, so a
	// transcript can be split per task. Optional: nil records nothing.
	Intervals agentevent.IntervalStorage
	// Claims tells which tasks a session still holds when it releases one.
	// Optional: with nil a release goes on with none.
	Claims agentevent.ClaimReader
	// Notifier announces stored events of bound sessions to live pages.
	// Optional: nil disables the push (pages then rely on their fallback poll).
	Notifier agentevent.ActivityNotifier
	// Routes holds the routing rules of the global hook mode. Optional: nil
	// means events of unbound sessions are not assigned to projects.
	Routes agentevent.RouteStorage
	Logger *zap.Logger
	// Clock is the time source; nil means utc.Now. Tests inject a fixed
	// clock to hit the 15/60 minute liveness boundaries.
	Clock func() time.Time
}

// Validate checks that every dependency is set.
func (c *Config) Validate() error {
	switch {
	case c.Storage == nil:
		return errors.New("agentevent: storage is required")
	case c.Tasks == nil:
		return errors.New("agentevent: task resolver is required")
	case c.Logger == nil:
		return errors.New("agentevent: logger is required")
	}
	return nil
}

// Service ingests hook events.
type Service struct {
	cfg   Config
	nowFn func() time.Time
	// turnEnded is optional, see OnTurnEnd.
	turnEnded func(ctx context.Context, sessionID string)
	// opened is optional, see OnOpened.
	opened func(ctx context.Context, projectID bson.ObjectID, sessionID string) error
}

// OnTurnEnd sets what runs after a turn of a session, or the session, ended.
func (s *Service) OnTurnEnd(f func(ctx context.Context, sessionID string)) { s.turnEnded = f }

// New validates cfg and creates the service.
func New(cfg Config) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	now := cfg.Clock
	if now == nil {
		now = utc.Now
	}
	return &Service{cfg: cfg, nowFn: now}, nil
}

// Ingest stores one hook event and updates its session.
//
// Rules: a successful PostToolUse of claim_task binds the session to the
// task; release_task for the bound task moves the binding to the task that the
// session still holds, or removes it (EndTask); a SessionEnd removes it and
// frees the claims of the session (freeClaims);
// Stop only marks the session ended (the binding stays, so the next prompt
// continues on the same task). Events of a bound session are kept forever,
// all others expire after model.RawRetention.
func (s *Service) Ingest(ctx context.Context, in *agentevent.IngestInput) (*agentevent.IngestResult, error) {
	h, err := model.ParseHook(in.Payload)
	if err != nil {
		return nil, err
	}
	now := s.nowFn()

	sess, err := s.cfg.Storage.FindSession(ctx, h.SessionID)
	if err != nil && !errors.Is(err, agentevent.ErrSessionNotFound) {
		return nil, fmt.Errorf("load session: %w", err)
	}

	if backSince(sess, h) {
		return &agentevent.IngestResult{Dropped: true}, nil
	}

	upd := &model.SessionUpdate{
		SessionID: h.SessionID, Machine: in.Machine, Cwd: h.Cwd,
		GitRemote: h.GitRemote, GitBranch: h.GitBranch, StartDir: h.StartDir, RepoRoot: h.RepoRoot,
		Name: h.SessionName, LastTool: h.ToolName, LastHook: h.HookEvent, At: now,
		PluginVersion: h.PluginVersion, DeliveryProblem: h.DeliveryProblem, Process: h.Process,
	}
	nameCaller(ctx, sess, h, upd)
	s.logPluginChange(ctx, sess, h, in.Machine)
	// The event belongs to the binding that was active when it arrived,
	// except a claim, which is linked to the task it just claimed.
	linked := bindingOf(sess)
	s.applyRules(ctx, h, upd, &linked, now)
	upd.Begun = upd.Reopen && h.HookEvent != model.HookSessionStart

	ev := &model.Event{
		SessionID: h.SessionID, HookEvent: h.HookEvent, ToolName: h.ToolName, Failed: h.ToolFailed,
		Cwd: h.Cwd, TranscriptPath: h.TranscriptPath, Machine: in.Machine,
		ReceivedAt: now, Payload: bson.M(in.Payload),
		ActorID: actor.FromContext(ctx, "").ID,
	}
	if sc := areascope.From(ctx); sc != nil {
		ev.Scoped, ev.ScopeAreas = true, sc.Areas
	}
	if linked != nil {
		ev.TaskID, ev.TaskKey = &linked.TaskID, linked.TaskKey
	} else {
		s.routeEvent(ctx, h, ev)
		if ev.TaskID == nil { // a branch-linked task keeps the event, like a binding
			exp := now.Add(model.RawRetention)
			ev.ExpireAt = &exp
		}
	}
	// Session first: if the event insert then fails, the liveness is still recorded.
	if err := s.cfg.Storage.ApplySession(ctx, upd); err != nil {
		return nil, err
	}
	if err := s.cfg.Storage.InsertEvent(ctx, ev); err != nil {
		return nil, err
	}
	s.trackInterval(ctx, sess, h, upd, now)
	freeErr := s.freeClaims(ctx, sess, h, now) // told at the end, so that the end is sent again
	if (sess == nil || sess.LastHook == "" || sess.OpenPending != nil) && !upd.Closed && ev.ProjectID != nil {
		s.tellOpened(ctx, *ev.ProjectID, h, now)
	}
	if upd.EndedAt != nil && s.turnEnded != nil {
		s.turnEnded(ctx, h.SessionID)
	}
	if linked != nil && s.cfg.Notifier != nil {
		s.cfg.Notifier.AgentActivity(tenant.Get(ctx), linked.TaskID.Hex())
	}
	if linked != nil && !endsBinding(sess, h) && renewsClaim(h) {
		s.renewClaim(ctx, linked)
	}
	if freeErr != nil {
		return nil, freeErr
	}
	res := &agentevent.IngestResult{}
	if linked != nil {
		res.TaskKey = linked.TaskKey
	}
	logctx.L(ctx, s.cfg.Logger).Debug("agent event stored", zap.String("tenant", tenant.Get(ctx)),
		zap.String("hook", h.HookEvent), zap.String("task", ev.TaskKey))
	return res, nil
}

func bindingOf(sess *model.Session) *model.Binding {
	if !sess.Bound() {
		return nil
	}
	return &model.Binding{TaskID: *sess.TaskID, TaskKey: sess.TaskKey}
}

// applyRules decides the binding change of this event. It writes only
// upd and linked.
func (s *Service) applyRules(ctx context.Context, h *model.Hook, upd *model.SessionUpdate, linked **model.Binding, now time.Time) {
	switch {
	case h.HookEvent == model.HookStop:
		upd.EndedAt = &now
	case h.HookEvent == model.HookNotification:
		// A notification is the agent asking for the person, not the person
		// or the agent working: it must not revive a turn that has ended.
	case h.HookEvent == model.HookSubagentStop:
		// The same: a background sub-agent that ends after the turn would
		// leave the session open and silent, which reads as stuck. If the
		// session goes on, its next event reopens the turn.
	case h.AfterCompaction:
		// An idle session is summed up too, and no Stop follows. One in a turn stays in it.
	case h.HookEvent == model.HookSessionEnd:
		upd.EndedAt, upd.Closed = &now, true
		upd.Unbind = true
	case h.HookEvent == model.HookPostToolUse && mcptool.IsIamhero(h.ToolName, model.ShortClaimTask) && !h.ToolFailed && h.TaskKey != "":
		upd.Reopen = true
		if b, free := s.resolve(ctx, h.TaskKey); b != nil {
			b.ID, *linked = bson.NewObjectID(), b
			if !free { // else it was released before this event came
				upd.Bind = b
			}
		}
	default:
		upd.Reopen = true
	}
}

// resolve finds the task through the task service, so tenant and the token's areas apply. One that
// is missing or outside the areas is no error: the event stays unlinked. free: its claim is gone.
func (s *Service) resolve(ctx context.Context, key string) (b *model.Binding, free bool) {
	t, err := s.cfg.Tasks.GetByKey(ctx, key)
	if err != nil {
		var xe *errx.Error
		if !errors.As(err, &xe) || xe.Kind() == errx.KindInternal {
			logctx.L(ctx, s.cfg.Logger).Warn("resolve claimed task", zap.String("key", key), zap.Error(err))
		}
		return nil, false
	}
	return &model.Binding{TaskID: t.ID, TaskKey: t.Key}, s.cfg.Claims != nil && t.Claim == nil
}

// logPluginChange writes one info line the first time a machine reports a
// plugin build, so the hub log answers "who updated the plugin and when"
// without asking the machine. It compares per machine: a new session on a
// build the machine already ran is not an update, and "from" is the build
// the machine's latest active session reported.
func (s *Service) logPluginChange(ctx context.Context, sess *model.Session, h *model.Hook, machine string) {
	if h.PluginVersion == "" || (sess != nil && sess.PluginVersion == h.PluginVersion) {
		return
	}
	seen, last, err := s.cfg.Storage.MachinePluginVersion(ctx, machine, h.PluginVersion)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Debug("plugin version lookup", zap.String("machine", machine), zap.Error(err))
		return
	}
	if seen {
		return
	}
	logctx.L(ctx, s.cfg.Logger).Info("plugin version changed", zap.String("tenant", tenant.Get(ctx)),
		zap.String("machine", machine), zap.String("session", h.SessionID),
		zap.String("from", last), zap.String("to", h.PluginVersion))
}
