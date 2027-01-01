package mcpserver

import (
	"context"
	"errors"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/errx"
)

// holdPR is hold_commit with a pull request. Any writer may, as with a commit.
func (s *Server) holdPR(ctx context.Context, in *HoldIn) (*mcp.CallToolResult, ReleaseMarkOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, ReleaseMarkOut{}, err
	}
	if in.PR <= 0 || in.SHA != "" {
		return nil, ReleaseMarkOut{}, errx.Validation("give either sha, a commit of the default branch, or pr, the number of an open pull request")
	}
	id, err := s.releaseProject(ctx, in.ProjectKey)
	if err != nil {
		return nil, ReleaseMarkOut{}, err
	}
	if s.cfg.Deliveries == nil {
		return nil, ReleaseMarkOut{}, delivery.ErrNoOpenPR
	}
	pr, err := s.cfg.Deliveries.HoldPR(ctx, id, in.Repo, in.PR, in.Reason)
	if err != nil {
		return nil, ReleaseMarkOut{}, err
	}
	return nil, ReleaseMarkOut{Mark: pullMark(pr, pr.Hold())}, nil
}

// clearMark ends a mark of a commit, or, when the project has none with this id,
// the hold of a pull request.
func (s *Server) clearMark(ctx context.Context, in *ClearMarkIn) (*mcp.CallToolResult, ReleaseMarkOut, error) {
	res, out, err := s.markCommit(ctx, in.ProjectKey, "clear a hold or an approval", func(id bson.ObjectID) (*releasemodel.Mark, error) {
		if isOrchestrator(ctx) {
			return s.releases.ClearOfAgent(ctx, id, in.MarkID)
		}
		return s.releases.Clear(ctx, id, in.MarkID)
	})
	if !errors.Is(err, release.ErrNoMark) || s.cfg.Deliveries == nil {
		return res, out, err
	}
	// markCommit has checked the right to clear.
	id, err := s.releaseProject(ctx, in.ProjectKey)
	if err != nil {
		return nil, ReleaseMarkOut{}, err
	}
	pr, hold, err := s.cfg.Deliveries.ClearPRHold(ctx, id, in.MarkID, isOrchestrator(ctx))
	if errors.Is(err, delivery.ErrNoHold) {
		return nil, ReleaseMarkOut{}, release.ErrNoMark
	}
	if err != nil {
		return nil, ReleaseMarkOut{}, err
	}
	return nil, ReleaseMarkOut{Mark: pullMark(pr, hold)}, nil
}

func pullMark(pr *deliverymodel.PR, h *deliverymodel.PRHold) ReleaseMark {
	out := ReleaseMark{ID: h.ID.Hex(), Kind: releasemodel.KindHold, SHA: pr.HeadSHA, PR: pr.Number, Repo: pr.Repo, Reason: h.Reason, By: h.ByName, At: h.At.UTC().Format(time.RFC3339)}
	if out.By == "" {
		out.By = h.ByID
	}
	if h.ClearedAt != nil {
		out.ClearedAt, out.ClearedBy = h.ClearedAt.UTC().Format(time.RFC3339), h.ClearedByName
		if out.ClearedBy == "" {
			out.ClearedBy = h.ClearedByID
		}
	}
	return out
}
