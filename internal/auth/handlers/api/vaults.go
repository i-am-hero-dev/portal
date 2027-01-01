package api

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/auth/views"
	"iamhero.dev/pkg/errx"
)

// VaultSources is what the Profile "Vaults" panel needs (HERO-125).
// The hub passes an adapter over the vault service, so the auth domain does
// not import it. All calls act in the signed-in user's tenant.
type VaultSources interface {
	VaultRows(ctx context.Context) ([]views.VaultRow, error)
	Create(ctx context.Context, name string) (code string, err error)
	NewCode(ctx context.Context, name string) (code string, err error)
	SetDisabled(ctx context.Context, name string, disabled bool) error
	HubURL() string
}

// SetVaults turns on the Vaults panel.
func (h *ViewHandler) SetVaults(v VaultSources) { h.vaults = v }

func (h *ViewHandler) registerVaultRoutes(r fiber.Router) {
	r.Get("/profile/vaults", func(c fiber.Ctx) error { return h.panel(c, "", "", nil) }) // the live rows
	r.Post("/profile/vaults", h.addVault)
	r.Post("/profile/vaults/:name/code", h.vaultCode)
	r.Post("/profile/vaults/:name/disable", func(c fiber.Ctx) error { return h.vaultDisable(c, true) })
	r.Post("/profile/vaults/:name/enable", func(c fiber.Ctx) error { return h.vaultDisable(c, false) })
}

// vaultsData builds the panel; a failed list leaves it empty, never fails
// the page.
func (h *ViewHandler) vaultsData(c fiber.Ctx) views.VaultsData {
	if h.vaults == nil {
		return views.VaultsData{}
	}
	d := views.VaultsData{HubURL: h.vaults.HubURL()}
	if rows, err := h.vaults.VaultRows(c.Context()); err == nil {
		d.Rows = rows
	}
	return d
}

// panel re-renders the panel after an action; a domain error (bad name,
// taken name) is shown inside it (status 200), anything else goes to the error handler.
func (h *ViewHandler) panel(c fiber.Ctx, name, code string, err error) error {
	var e *errx.Error
	if err != nil && !asDomain(err, &e) {
		return err
	}
	d := h.vaultsData(c)
	if err != nil {
		// 200 on purpose: htmx swaps only 2xx, and the panel carries its own
		// error line (CLAUDE.md: a form that re-renders with its own error).
		d.Error = e.Error()
		d.Name = name
	} else if code != "" {
		d.Code, d.CodeFor = code, name
	}
	return renderTempl(c, views.VaultsPanel(d))
}

func (h *ViewHandler) addVault(c fiber.Ctx) error {
	if h.vaults == nil {
		return fiber.ErrNotFound
	}
	name := c.FormValue("name")
	code, err := h.vaults.Create(c.Context(), name)
	return h.panel(c, name, code, err)
}

func (h *ViewHandler) vaultCode(c fiber.Ctx) error {
	if h.vaults == nil {
		return fiber.ErrNotFound
	}
	name := c.Params("name")
	code, err := h.vaults.NewCode(c.Context(), name)
	return h.panel(c, name, code, err)
}

func (h *ViewHandler) vaultDisable(c fiber.Ctx, disabled bool) error {
	if h.vaults == nil {
		return fiber.ErrNotFound
	}
	return h.panel(c, "", "", h.vaults.SetDisabled(c.Context(), c.Params("name"), disabled))
}

func asDomain(err error, target **errx.Error) bool { return errors.As(err, target) }
