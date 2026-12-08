package vault

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/pkg/errx"
)

// TokenHeader carries the source token. It is not "Authorization: Bearer",
// so the API-token middleware never mistakes a vault machine for an agent.
const TokenHeader = "X-Vault-Token" //nolint:gosec // a header name, not a credential

// Handler serves the three calls a files-proxy machine makes. They are
// public routes: the enroll code or the source token is the credential.
type Handler struct{ svc *Service }

// NewHandler wraps the service.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// RegisterPublicRoutes mounts /api/vaults/{enroll,heartbeat,usage}.
func (h *Handler) RegisterPublicRoutes(app fiber.Router) {
	app.Post("/api/vaults/enroll", h.enroll)
	app.Post("/api/vaults/heartbeat", h.heartbeat)
	app.Post("/api/vaults/usage", h.usage)
}

type enrollIn struct {
	Code string `json:"code"`
}

func (h *Handler) enroll(c fiber.Ctx) error {
	var in enrollIn
	if err := c.Bind().JSON(&in); err != nil || in.Code == "" {
		return errx.Validation(`body must be {"code":"…"}`)
	}
	out, err := h.svc.Enroll(c.Context(), in.Code)
	if err != nil {
		return err
	}
	return c.JSON(out)
}

func (h *Handler) heartbeat(c fiber.Ctx) error {
	var in BeatIn
	if err := c.Bind().JSON(&in); err != nil {
		return errx.Validation("heartbeat body is not valid JSON")
	}
	out, err := h.svc.Heartbeat(c.Context(), c.Get(TokenHeader), in)
	if err != nil {
		return err
	}
	return c.JSON(out)
}

type usageIn struct {
	Uses []Use `json:"uses"`
}

type usageOut struct {
	Recorded int `json:"recorded"`
}

func (h *Handler) usage(c fiber.Ctx) error {
	var in usageIn
	if err := c.Bind().JSON(&in); err != nil {
		return errx.Validation("usage body is not valid JSON")
	}
	if err := h.svc.ReportUsage(c.Context(), c.Get(TokenHeader), in.Uses); err != nil {
		return err
	}
	return c.JSON(usageOut{Recorded: len(in.Uses)})
}
