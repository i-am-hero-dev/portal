package mcpserver

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/errx"
)

// dispatchScope is the project a dispatch is limited to: the one named, else
// the one whose tasks the instruction names, else the sender's own. A sender
// that works in a project cannot name another. The zero id means no limit: the
// instruction is about no project.
func (s *Server) dispatchScope(ctx context.Context, in *DispatchIn) (bson.ObjectID, error) {
	named, err := s.dispatchProject(ctx, in)
	if err != nil {
		return bson.NilObjectID, err
	}
	from, err := s.dispatchSender(ctx, in.FromSessionID)
	if err != nil {
		return bson.NilObjectID, err
	}
	switch {
	case named == nil && (from == nil || len(from.Projects) == 0):
		return bson.NilObjectID, nil
	case named == nil && len(from.Projects) == 1:
		return from.Projects[0].ID, nil
	case named != nil && (from == nil || len(from.Projects) == 0 || model.InProject(from.Projects, named.ID) || projectKeyOf(from.TaskKey) == named.Key):
		return named.ID, nil
	}
	own, err := s.projectsText(ctx, from)
	if err != nil {
		return bson.NilObjectID, err
	}
	if named == nil {
		return bson.NilObjectID, errx.Validation("your session works in " + own + "; pass project_key")
	}
	return bson.NilObjectID, errx.Conflict("your session works in " + own + ", not in " + named.Key + "; nothing was sent")
}

// dispatchProject is the project the call itself names, or nil.
func (s *Server) dispatchProject(ctx context.Context, in *DispatchIn) (*projectmodel.Project, error) {
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, err
	}
	named := idx.namedIn(in.Instruction)
	if in.ProjectKey != "" {
		p, perr := s.projectByKey(ctx, in.ProjectKey)
		if perr != nil {
			return nil, perr
		}
		// "DEMO-1, after FILM-3" is about DEMO; only FILM-3 is not.
		if len(named) > 0 && !slices.ContainsFunc(named, func(n *projectmodel.Project) bool { return n.ID == p.ID }) {
			return nil, errx.Conflict("the instruction is about a task of " + named[0].Key + ", not of " + p.Key + "; nothing was sent")
		}
		return p, nil
	}
	switch len(named) {
	case 0:
		return nil, nil //nolint:nilnil // it names no project
	case 1:
		return named[0], nil
	}
	return nil, errx.Validation("the instruction names tasks of several projects; send one dispatch per project, or pass project_key")
}

// dispatchSender is the calling session, or nil when it did not say who it is.
func (s *Server) dispatchSender(ctx context.Context, id string) (*model.SessionRow, error) {
	if id == "" || s.cfg.Sessions == nil {
		return nil, nil //nolint:nilnil // no sender given
	}
	from, err := s.knownSession(ctx, id)
	switch {
	case err != nil:
		return nil, err
	case from == nil:
		return nil, errx.NotFound("from_session_id: session not found")
	case !from.ProjectsKnown:
		return nil, errProjectsUnread
	}
	return from, nil
}
