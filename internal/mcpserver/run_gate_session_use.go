package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/orchestrator"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// checkRoleReviewer lets an orchestrator run start a review only by a session that
// the settings of the project let review. A review without a session is a hosted
// one, and any other caller is not limited.
func (s *Server) checkRoleReviewer(ctx context.Context, t *taskmodel.Task, sessionID string) error {
	if !isOrchestrator(ctx) || sessionID == "" {
		return s.checkAwaySession(ctx, sessionID, orchmodel.UseReviews)
	}
	if s.orchestrators == nil {
		return errRunScope("start a review by a session: this server cannot read which sessions review")
	}
	fit, err := s.orchestrators.ReviewSessions(ctx, t.ProjectID)
	if err != nil {
		return fmt.Errorf("read which sessions review: %w", err)
	}
	if slices.Contains(fit, sessionID) {
		return s.checkAwaySession(ctx, sessionID, orchmodel.UseReviews)
	}
	return errx.Forbidden("session " + sessionID + " does not review by the orchestrator settings of this project; no review was started. " +
		s.fitting(ctx, t.ProjectID, "Sessions that may review", orchmodel.UseReviews, fit))
}

// checkRoleReceiver lets an orchestrator run write only to a session that the
// settings of the project use, for tasks or for reviews, or to the one that holds
// the task: work that is going on can still be steered after the owner took its
// session off the list. A message about no task (t is nil) has no holder. Any other
// caller is not limited.
func (s *Server) checkRoleReceiver(ctx context.Context, projectID bson.ObjectID, t *taskmodel.Task, sessionID string) error {
	if !isOrchestrator(ctx) {
		return nil
	}
	if s.orchestrators == nil || t == nil && projectID.IsZero() {
		return errRunScope("write to a session: this server cannot read which sessions the orchestrator uses")
	}
	sessionID = strings.TrimSpace(sessionID)
	tasks, err := s.orchestrators.TaskSessions(ctx, projectID)
	if err != nil {
		return fmt.Errorf("read which sessions get tasks: %w", err)
	}
	reviews, err := s.orchestrators.ReviewSessions(ctx, projectID)
	if err != nil {
		return fmt.Errorf("read which sessions review: %w", err)
	}
	used := slices.Concat(tasks, reviews)
	if slices.Contains(used, sessionID) {
		return nil
	}
	if t == nil {
		return errx.Forbidden("session " + sessionID + " is not used by the orchestrator settings of this project; nothing was sent. " +
			s.fitting(ctx, projectID, "Sessions it may write to", "", used))
	}
	target, err := s.knownSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if holdsClaim(target, t) {
		return nil
	}
	return errx.Forbidden("session " + sessionID + " is not used by the orchestrator settings of this project and does not hold " + t.Key + "; nothing was sent. " +
		s.fitting(ctx, projectID, "Sessions it may write to", "", used, s.reachableHolder(ctx, t)...))
}

// holdsClaim: the active claim of the task was taken by this session. The task that
// a session is linked to does not say that: the link can outlive the claim.
func holdsClaim(r *model.SessionRow, t *taskmodel.Task) bool {
	return r != nil && t.Claim.ActiveAt(utc.Now()) && r.Holds(t.Claim.ActorID)
}

// reachableHolder is the session that holds the task, when a message about it would
// be taken: nothing is suggested that is then refused.
func (s *Server) reachableHolder(ctx context.Context, t *taskmodel.Task) []orchestrator.Session {
	now := utc.Now()
	if s.cfg.Sessions == nil || !t.Claim.ActiveAt(now) {
		return nil
	}
	rows, err := s.cfg.Sessions.ListSessions(ctx)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("the holder of the task for a refusal", zap.String("task", t.Key), zap.Error(err))
		return nil
	}
	for i := range rows {
		r := &rows[i]
		if holdsClaim(r, t) && r.HasLiveChannel(now) && model.MayHear(r.Projects, &r.Session, t.ID, t.ProjectID) {
			return []orchestrator.Session{{ID: r.SessionID, Name: r.DisplayName()}}
		}
	}
	return nil
}

// fitting names those of the sessions that are open in the project,
// or all of them when that cannot be read, and the ones in also, each once.
func (s *Server) fitting(ctx context.Context, projectID bson.ObjectID, what, use string, ids []string, also ...orchestrator.Session) string {
	if len(ids)+len(also) == 0 {
		return what + ": none."
	}
	open, err := s.orchestrators.OpenSessions(ctx, projectID)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("open sessions for a refusal", zap.String("project_id", projectID.Hex()), zap.Error(err))
	}
	var fit []orchestrator.Session
	for _, id := range ids {
		if i := slices.IndexFunc(open, func(o orchestrator.Session) bool { return o.ID == id }); i >= 0 && !open[i].Away() && !open[i].Unused() && !open[i].Refuses(use) {
			fit = append(fit, open[i])
		} else if err != nil {
			fit = append(fit, orchestrator.Session{ID: id})
		}
	}
	var names []string
	for _, o := range append(fit, also...) {
		name := o.ID
		if o.Name != "" {
			name = fmt.Sprintf("%s %q", o.ID, o.Name)
		}
		if !slices.ContainsFunc(names, func(n string) bool { return n == o.ID || strings.HasPrefix(n, o.ID+" ") }) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return what + ": none is open now."
	}
	return what + ": " + strings.Join(names, "; ") + "."
}
