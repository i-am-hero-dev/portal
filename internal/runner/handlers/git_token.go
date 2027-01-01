package handlers

import (
	"errors"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// gitToken answers a finished token operation. One that left no token in the cache is queued
// once more, under an id of its own: the finished one would answer the same for ever.
func (h *Handler) gitToken(c fiber.Ctx, rn *model.Runner, in *service.GitOperation, out service.GitResult) error {
	missing := out.Reason
	switch {
	case out.StaleEpoch:
		return runner.ErrStaleEpoch
	case out.Code != 0 && !out.NoToken:
		return fiber.NewError(out.Code, out.Reason)
	case !out.NoToken:
		token, err := h.gitTokens.GitOperationToken(c.Context(), rn, in)
		if err == nil {
			return c.JSON(token)
		}
		if !errors.Is(err, ghinstall.ErrTokenNotCached) {
			return err
		}
		missing = err.Error()
	}
	log := logctx.L(c.Context(), h.log)
	fields := []zap.Field{zap.String("repo", in.Repo), zap.String("operation", in.ID), zap.String("missing", missing)}
	if in.Again {
		log.Error("GitHub token missing after the second try too", fields...)
		return ghinstall.ErrTokenNotCached
	}
	in.Again = true
	// Ask first: an earlier poll may have queued it already.
	second, done, err := h.gitOps.Status(c.Context(), in, true)
	var domain *errx.Error
	switch {
	case errors.As(err, &domain) && domain.Kind() == errx.KindNotFound:
		log.Error("GitHub token missing after a done operation, queued again", fields...)
		if _, _, err = h.gitOps.Status(c.Context(), in, false); err != nil {
			return err
		}
	case err != nil:
		return err
	case done:
		return h.gitToken(c, rn, in, second)
	}
	return gitPending(c)
}
