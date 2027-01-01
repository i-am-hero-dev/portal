package handlers

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/views"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/errx"
)

// ProjectLister lists the projects the person can put a folder into.
type ProjectLister interface {
	List(ctx context.Context) ([]*projectmodel.Project, error)
}

// FolderRules adds a folder to a project.
type FolderRules interface {
	AddDirectory(ctx context.Context, projectID, dir string) (*model.Route, int, error)
}

// WithFolders offers "add this folder to a project" on sessions that work in
// no project.
func (h *AllSessionsHandler) WithFolders(p ProjectLister, r FolderRules) *AllSessionsHandler {
	h.projects, h.folders = p, r
	return h
}

// addFolder puts the session's folder into the chosen project. The folder is
// read from the stored session, never from the form. Only the owner's browser
// may do it: an agent could otherwise let itself into a project.
func (h *AllSessionsHandler) addFolder(c fiber.Ctx) error {
	if h.folders == nil {
		return errx.NotFound("adding a folder is not configured")
	}
	if err := requireOwnerSession(c); err != nil {
		return err
	}
	if c.Get("HX-Request") != "true" {
		return errx.Forbidden("this action runs from the Sessions page")
	}
	sid := c.Params("sid")
	if !sessionIDRe.MatchString(sid) {
		return errx.Validation("invalid session id")
	}
	pid, err := bson.ObjectIDFromHex(c.FormValue("project"))
	if err != nil {
		return errx.Validation("Choose a project first")
	}
	s, err := h.list.GetSession(c.Context(), sid)
	if err != nil {
		return err
	}
	dir := views.SessionFolder(&s.Session)
	if dir == "" {
		return errx.Validation("this session has not reported its folder")
	}
	r, _, err := h.folders.AddDirectory(c.Context(), pid.Hex(), dir)
	if err != nil {
		return err
	}
	return h.answer(c, sid, func(v *views.AllSessionsView) {
		v.Folders.Added = &views.FolderAdded{SessionID: s.SessionID, Folder: r.Pattern, ProjectID: pid.Hex(), ProjectKey: r.ProjectKey}
	})
}
