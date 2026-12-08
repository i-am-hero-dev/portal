package handlers

import (
	"context"
	"regexp"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
)

var projectKeyRe = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,15}$`)

// VerifyTemplates lists a tenant's verify templates (HERO-285).
type VerifyTemplates interface {
	List(ctx context.Context, project string) ([]proto.VerifyTemplate, error)
}

// SetVerifyTemplates enables POST /api/runner/v1/verify-templates; without
// it the runner gets the built-ins.
func (h *Handler) SetVerifyTemplates(v VerifyTemplates) { h.verifyTpls = v }

func (h *Handler) registerVerifyAPI(api fiber.Router) {
	api.Post("/verify-templates", h.verifyTemplates)
}

// verifyTemplates answers a runner (tenant from its token) with the
// templates its verify step uses; the runner caches the answer.
func (h *Handler) verifyTemplates(c fiber.Ctx) error {
	if h.verifyTpls == nil {
		return c.JSON(proto.VerifyTemplates{Templates: proto.BuiltinVerifyTemplates()})
	}
	// The runner names the run's project (HERO-286) so project templates
	// come over the private ones; no body = private and shared only.
	var req proto.VerifyTemplatesRequest
	if len(c.Body()) > 0 {
		if err := c.Bind().JSON(&req); err != nil {
			return errx.Validation("verify templates: bad request body")
		}
	}
	if req.Project != "" && !projectKeyRe.MatchString(req.Project) {
		return errx.Validation("verify templates: bad project key")
	}
	list, err := h.verifyTpls.List(c.Context(), req.Project)
	if err != nil {
		return err
	}
	return c.JSON(proto.VerifyTemplates{Templates: list})
}

// VerifyTemplateStore is what SetVerifyTemplates was given; MCP edits the
// templates through it (HERO-285).
func (h *Handler) VerifyTemplateStore() VerifyTemplates { return h.verifyTpls }
