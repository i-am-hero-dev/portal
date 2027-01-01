package model

import "go.mongodb.org/mongo-driver/v2/bson"

// Place is where a session works, as its hook reported it. Empty parts are
// unknown (an older plugin, a folder without git) and match nothing.
type Place struct {
	Cwd string
	// StartDir is the folder the session was started in, symlinks resolved,
	// so a rule written with the real path also catches a linked one.
	StartDir string
	// RepoRoot is the main checkout of the repository. For a worktree it is
	// not the worktree's own folder, so a worktree outside the project's
	// folder still belongs to it when the repository has no remote.
	RepoRoot  string
	GitRemote string
}

// ProjectRef names a project a session works in.
type ProjectRef struct {
	ID  bson.ObjectID
	Key string
}

// Place is what the session reported about its folder and repository.
func (s *Session) Place() Place {
	return Place{Cwd: s.Cwd, StartDir: s.StartDir, RepoRoot: s.RepoRoot, GitRemote: s.GitRemote}
}

// MatchRoutes returns the rules that decide the project of a place. The repo
// is the strongest identity; then the deepest folder around the session; then
// the deepest folder around its main checkout. A weaker match is not added to
// a stronger one: a wide folder rule (/code) must not pull in the sessions of
// another project's repo below it. Several rules come back only when the same
// folder is listed in several projects.
func MatchRoutes(routes []Route, p Place) []Route {
	if remote := NormalizeRemote(p.GitRemote); remote != "" {
		for i := range routes {
			if r := &routes[i]; !r.IsPending() && r.Kind == RouteGitRemote && r.Pattern == remote {
				return []Route{*r}
			}
		}
	}
	if found := deepestFolder(routes, p.Cwd, p.StartDir); len(found) > 0 {
		return found
	}
	return deepestFolder(routes, p.RepoRoot)
}

// deepestFolder returns the confirmed directory rules with the longest
// pattern that contains one of the folders.
func deepestFolder(routes []Route, folders ...string) []Route {
	best := make([]Route, 0, 1)
	for i := range routes {
		r := &routes[i]
		if r.IsPending() || r.Kind != RouteCwdPrefix || !containsAny(r.Pattern, folders) {
			continue
		}
		switch {
		case len(best) == 0 || len(r.Pattern) > len(best[0].Pattern):
			best = append(best[:0], *r)
		case r.Pattern == best[0].Pattern:
			best = append(best, *r)
		}
	}
	return best
}

func containsAny(prefix string, folders []string) bool {
	for _, f := range folders {
		if f != "" && CwdMatches(prefix, f) {
			return true
		}
	}
	return false
}

// ProjectsOf is the one answer to "which project does this session work in":
// none when no rule fits, several only for a folder listed in several projects.
func ProjectsOf(routes []Route, s *Session) []ProjectRef {
	found := MatchRoutes(routes, s.Place())
	out := make([]ProjectRef, 0, len(found))
	for i := range found {
		out = append(out, ProjectRef{ID: found[i].ProjectID, Key: found[i].ProjectKey})
	}
	return out
}

// InProject reports whether id is among the projects.
func InProject(projects []ProjectRef, id bson.ObjectID) bool {
	for _, p := range projects {
		if p.ID == id {
			return true
		}
	}
	return false
}

// MayHear reports whether a message about a task may go to the session: it
// works in the task's project, or it already holds this very task.
func MayHear(projects []ProjectRef, s *Session, taskID, projectID bson.ObjectID) bool {
	return InProject(projects, projectID) || (s.TaskID != nil && *s.TaskID == taskID)
}
