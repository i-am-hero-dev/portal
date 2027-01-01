package views

import (
	"net/url"

	"iamhero.dev/internal/agentevent/model"
)

// ProjectChoice is one project of the "add this folder" form.
type ProjectChoice struct {
	ID   string
	Name string
}

// FolderForm is the "add this folder to a project" form of the page.
type FolderForm struct {
	// Choices are the projects to pick from; empty when no row needs them.
	Choices []ProjectChoice
	// Added is the folder that was just added.
	Added *FolderAdded
}

// SessionFolder is the folder a rule for this session would name: the main
// checkout of its repository, so its worktrees are covered too, else the
// folder it works in. "" when the session never reported one.
func SessionFolder(s *model.Session) string {
	if s.RepoRoot != "" {
		return s.RepoRoot
	}
	return s.Cwd
}

// noProject reports a session that is known to work in no project.
func noProject(r *AllSessionRow) bool { return r.ProjectsKnown && len(r.Projects) == 0 }

// noFolder reports a session in no project whose folder iamhero was never
// told: no rule can be made for it.
func noFolder(r *AllSessionRow) bool {
	return noProject(r) && !r.Hidden && SessionFolder(&r.Session) == ""
}

// noProjectTitle says why the session is in no project.
func noProjectTitle(r *AllSessionRow) string {
	why := "No project lists this session's folder or repo."
	if noFolder(r) {
		why = "This session has not reported its folder, so its project is unknown."
	}
	return why + " Agents cannot send it messages about a task it does not hold; you can."
}

// noFolderText is the line under the row. A session known only by its channel
// has no computer in the row either.
func noFolderText(r *AllSessionRow) string {
	if r.Machine == "" {
		return "this session has reported neither its folder nor its computer"
	}
	return "this session has not reported its folder"
}

// canAddFolder reports whether the row offers the form.
func canAddFolder(r *AllSessionRow, v *AllSessionsView) bool {
	return noProject(r) && v.Folders != nil && len(v.Folders.Choices) > 0 && isRule(SessionFolder(&r.Session))
}

// tooWide reports a session in a folder no rule may name, such as /tmp.
func tooWide(r *AllSessionRow) bool {
	dir := SessionFolder(&r.Session)
	return noProject(r) && dir != "" && !isRule(dir)
}

func isRule(dir string) bool {
	_, err := model.NewRoute(model.RouteCwdPrefix, dir)
	return err == nil
}

// FolderAdded is the result of the form, shown in the row it was sent from.
type FolderAdded struct {
	SessionID, Folder, ProjectID, ProjectKey string
}

func addedHere(r *AllSessionRow, v *AllSessionsView) bool {
	return v.Folders != nil && v.Folders.Added != nil && v.Folders.Added.SessionID == r.SessionID
}

// projectURL is the form target of a row (path-escaped like sendURL).
func projectURL(sessionID string) string {
	return "/sessions/" + url.PathEscape(sessionID) + "/project"
}
