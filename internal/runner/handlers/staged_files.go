package handlers

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/service"
)

// DirectFiles hands out the grant for a file that goes past the hub to the object
// store; the attachment service implements it.
type DirectFiles interface {
	SupportsDirectUploads() bool
	PrepareRunUpload(ctx context.Context, taskID bson.ObjectID, in attachment.RunUpload, name string, size int) (attachment.RunPreparation, error)
}

type runDirectFiles struct {
	runs runner.RunStorage
	svc  DirectFiles
}

func (h *Handler) WithDirectFiles(runs runner.RunStorage, svc DirectFiles) {
	if svc != nil && svc.SupportsDirectUploads() {
		h.directFiles = &runDirectFiles{runs: runs, svc: svc}
	}
}

func (h *Handler) prepareRunFile(c fiber.Ctx, shot bool) error {
	rn := FromContext(c.Context())
	id, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return runner.ErrRunNotFound
	}
	r, err := service.FileRun(c.Context(), h.directFiles.runs, rn.TenantID, rn.ID, id, shot)
	if err != nil {
		return err
	}
	var req struct {
		Name string `json:"name"`
		Size int    `json:"size"`
	}
	if bindErr := c.Bind().JSON(&req); bindErr != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid upload metadata")
	}
	// A result file refused here never reaches the waiter, so its reason is
	// recorded now. Screenshots have no such list.
	refuse := func(cause error) error {
		if shot || h.runs == nil {
			return cause
		}
		return h.runs.RefuseFile(c.Context(), r, req.Name, cause)
	}
	if _, nameErr := service.CheckStagedFileName(req.Name, shot); nameErr != nil {
		return refuse(nameErr)
	}
	out, err := h.directFiles.svc.PrepareRunUpload(c.Context(), r.TaskID,
		attachment.RunUpload{LeaseEpoch: r.LeaseEpoch, RunID: id, RunnerID: rn.ID, Shot: shot}, req.Name, req.Size)
	if err != nil {
		return refuse(err)
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(out)
}
