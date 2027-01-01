package handlers

import (
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/reponame"
)

func (h *Handler) SetGitOperations(ops service.GitOperations, tokens service.GitTokens) {
	h.gitOps, h.gitTokens = ops, tokens
}

func (h *Handler) gitOperation(c fiber.Ctx, in *service.GitOperation) (bool, error) {
	raw := c.Get(proto.GitOperationHeader)
	if raw == "" || h.gitOps == nil {
		return false, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return true, fiber.NewError(fiber.StatusBadRequest, "invalid Git operation ID")
	}
	owner, repo, valid := strings.Cut(in.Repo, "/")
	if !valid || !reponame.ValidPart(owner) || !reponame.ValidPart(repo) || len(in.Head) > 256 || len(in.Base) > 256 {
		return true, fiber.NewError(fiber.StatusUnprocessableEntity, "invalid Git operation input")
	}
	rn := FromContext(c.Context())
	in.LeaseEpoch, _ = proto.LeaseEpoch(c.Context())
	in.ID, in.TenantID, in.RunnerID, in.RunnerName, in.OwnerID = id.String(), rn.TenantID, rn.ID, rn.Name, rn.OwnerID
	c.Set(fiber.HeaderCacheControl, "no-store")
	out, done, err := h.gitOps.Status(c.Context(), in, c.Get(proto.GitPendingHeader) == "1")
	if err != nil {
		return true, err
	}
	if !done {
		return true, gitPending(c)
	}
	if in.Kind == service.GitPush || in.Kind == service.GitPull {
		return true, h.gitToken(c, rn, in, out)
	}
	if out.StaleEpoch {
		return true, runner.ErrStaleEpoch
	}
	if out.Code != 0 {
		return true, fiber.NewError(out.Code, out.Reason)
	}
	switch in.Kind {
	case service.GitAccess:
		return true, c.JSON(out.Access)
	default:
		return true, c.JSON(out.Delivery)
	}
}

func gitPending(c fiber.Ctx) error {
	c.Set(proto.GitPendingHeader, "1")
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"state": "pending"})
}
