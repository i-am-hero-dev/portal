// Package mcpserver — tools_session_project.go: a message goes only to a
// session that works in the project it is about. Sessions of one person sit in
// different projects, and a wrong id would hand one project's work, with its
// data, to an agent of another. There is no override for agents: the owner
// adds the session's folder or repo to the project, or writes from the web.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/utc"
)

var errProjectsUnread = errx.Conflict("the project rules of the sessions could not be read, so nothing was sent; try again")

// refuseMismatch keeps a message inside its project. The sender's project is
// checked always; then the task the message is about (t), or, without one, the
// project it names and the tasks its text names. Only with t may the text mention
// a task of another project. An unknown session passes: the send reports it.
func (s *Server) refuseMismatch(ctx context.Context, in *SendSessionMessageIn, t *taskmodel.Task) error {
	target, err := s.knownSession(ctx, in.SessionID)
	if err != nil || target == nil {
		return err
	}
	return s.refuseMismatchWith(ctx, target, in, t)
}

// refuseMismatchWith is refuseMismatch for a receiver that is at hand.
func (s *Server) refuseMismatchWith(ctx context.Context, target *model.SessionRow, in *SendSessionMessageIn, t *taskmodel.Task) error {
	if err := s.refuseOtherSender(ctx, target, in.FromSessionID); err != nil {
		return err
	}
	if t != nil {
		return s.refuseOutsideTask(ctx, target, t)
	}
	if in.ProjectKey != "" {
		if err := s.refuseOutsideProject(ctx, target, in.ProjectKey); err != nil {
			return err
		}
	}
	return s.refuseOutsideText(ctx, target, in.Text)
}

// refuseOutsideTask refuses a message about t to a session that neither works
// in the task's project nor holds the task.
func (s *Server) refuseOutsideTask(ctx context.Context, target *model.SessionRow, t *taskmodel.Task) error {
	if model.MayHear(target.Projects, &target.Session, t.ID, t.ProjectID) {
		return nil
	}
	return s.outsideProject(ctx, target, projectKeyOf(t.Key), func(r *model.SessionRow) bool {
		return model.InProject(r.Projects, t.ProjectID)
	})
}

// refuseOutsideProject refuses a message about a project to a session that does
// not work there.
func (s *Server) refuseOutsideProject(ctx context.Context, target *model.SessionRow, key string) error {
	p, err := s.projectByKey(ctx, key)
	if err != nil {
		return err
	}
	fits := func(r *model.SessionRow) bool { return model.InProject(r.Projects, p.ID) }
	if fits(target) {
		return nil
	}
	return s.outsideProject(ctx, target, p.Key, fits)
}

// refuseOtherSender: a sender that works in a project writes only to sessions
// of that project or of none.
func (s *Server) refuseOtherSender(ctx context.Context, target *model.SessionRow, fromID string) error {
	if fromID == "" {
		return nil
	}
	from, err := s.knownSession(ctx, fromID)
	if err != nil || from == nil {
		return err
	}
	if !from.ProjectsKnown || !target.ProjectsKnown {
		return errProjectsUnread
	}
	if len(from.Projects) == 0 || len(target.Projects) == 0 || sharesProject(from, target) {
		return nil
	}
	want, err := s.projectsText(ctx, from)
	if err != nil {
		return err
	}
	return s.outsideProject(ctx, target, want, func(r *model.SessionRow) bool { return sharesProject(from, r) })
}

// refuseOutsideText: a text that names task keys goes only to a session of
// their projects, or to the one that holds the named task.
func (s *Server) refuseOutsideText(ctx context.Context, target *model.SessionRow, text string) error {
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return err
	}
	for _, p := range idx.namedIn(text) {
		if model.InProject(target.Projects, p.ID) || (target.TaskKey != "" && slices.Contains(taskkey.Find(text, p.Key), target.TaskKey)) {
			continue
		}
		return s.outsideProject(ctx, target, p.Key, func(r *model.SessionRow) bool { return model.InProject(r.Projects, p.ID) })
	}
	return nil
}

// knownSession is the session's row, or nil when no hook has reported it. A
// failed read is an error: a check that cannot be made refuses.
func (s *Server) knownSession(ctx context.Context, id string) (*model.SessionRow, error) {
	if s.cfg.Sessions == nil {
		return nil, nil //nolint:nilnil // no session list: nothing can be sent either
	}
	r, err := s.cfg.Sessions.GetSession(ctx, strings.TrimSpace(id))
	if errors.Is(err, agentevent.ErrSessionNotFound) {
		return nil, nil //nolint:nilnil // unknown: the send reports it
	}
	return r, err
}

// outsideProject is the refusal: where the session works, and which open
// sessions would fit.
func (s *Server) outsideProject(ctx context.Context, target *model.SessionRow, want string, fits func(*model.SessionRow) bool) error {
	if !target.ProjectsKnown {
		return errProjectsUnread
	}
	msg := fmt.Sprintf("session %s works %s, not in %s; nothing was sent.", target.SessionID, s.worksIn(ctx, target), want)
	rows, err := s.cfg.Sessions.ListSessions(ctx)
	if err != nil {
		return errx.Conflict(msg + " list_sessions with project_key shows the sessions that fit.")
	}
	now := utc.Now()
	var names []string
	for i := range rows {
		r := &rows[i]
		if r.SessionID == target.SessionID || r.Closed || !r.HasLiveChannel(now) || !fits(r) {
			continue
		}
		if len(names) == maxAlternatives {
			names = append(names, "… (list_sessions with project_key shows all)")
			break
		}
		names = append(names, fmt.Sprintf("%s %q on %s", r.SessionID, r.DisplayName(), machineName(r.Machine)))
	}
	if len(names) == 0 {
		return errx.Conflict(msg + " No open session works in " + want + " now. If this one should, its folder (add_directory) or repo (add_repo) must be in the project; the owner confirms it.")
	}
	return errx.Conflict(msg + " Open sessions in " + want + ": " + strings.Join(names, "; ") + ".")
}

// worksIn says where a session works, naming only projects the caller may see.
func (s *Server) worksIn(ctx context.Context, r *model.SessionRow) string {
	if len(r.Projects) == 0 {
		return "in no project"
	}
	if idx, err := s.loadProjects(ctx); err == nil {
		if keys := idx.visibleKeys(r.Projects); len(keys) > 0 {
			return "in " + strings.Join(keys, ", ")
		}
	}
	return "in another project"
}

// projectByKey finds a project the caller may see.
func (s *Server) projectByKey(ctx context.Context, key string) (*projectmodel.Project, error) {
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, err
	}
	if p := idx.byKey(strings.TrimSpace(key)); p != nil {
		return p, nil
	}
	return nil, errx.NotFound("project not found: " + key)
}

// namedIn returns the projects whose task keys the text names, by key.
func (idx projectIndex) namedIn(text string) []*projectmodel.Project {
	var out []*projectmodel.Project
	for _, p := range idx {
		if taskkey.First(text, p.Key) != "" {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b *projectmodel.Project) int { return strings.Compare(a.Key, b.Key) })
	return out
}

// visibleKeys are the keys of the projects the caller may see: a token limited
// to some areas does not learn the others' names.
func (idx projectIndex) visibleKeys(refs []model.ProjectRef) []string {
	var out []string
	for _, r := range refs {
		if p := idx[r.ID.Hex()]; p != nil {
			out = append(out, p.Key)
		}
	}
	return out
}

// sharesProject reports whether two sessions work for one project: both sit in
// it, or holds a task of it.
func sharesProject(a, b *model.SessionRow) bool {
	held := projectKeyOf(a.TaskKey)
	return holdsTaskIn(a, b) || holdsTaskIn(b, a) || (held != "" && held == projectKeyOf(b.TaskKey)) ||
		slices.ContainsFunc(a.Projects, func(p model.ProjectRef) bool { return model.InProject(b.Projects, p.ID) })
}

func holdsTaskIn(holder, other *model.SessionRow) bool {
	key := projectKeyOf(holder.TaskKey)
	return key != "" && slices.ContainsFunc(other.Projects, func(p model.ProjectRef) bool { return p.Key == key })
}

// projectsText names the projects of a session that the caller may see.
func (s *Server) projectsText(ctx context.Context, r *model.SessionRow) (string, error) {
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return "", err
	}
	if keys := idx.visibleKeys(r.Projects); len(keys) > 0 {
		return strings.Join(keys, " or "), nil
	}
	return "the project of the sending session", nil
}

// projectKeyOf is the project part of a task key: what stands before the last dash.
func projectKeyOf(taskKey string) string {
	if i := strings.LastIndex(taskKey, "-"); i > 0 {
		return taskKey[:i]
	}
	return taskKey
}
