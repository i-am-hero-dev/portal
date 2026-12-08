package oauth

import (
	"context"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// AreaLister returns the user's project areas, offered on the consent page
// so a work agent can be limited to the work area.
type AreaLister interface {
	Areas(ctx context.Context) ([]string, error)
}

// chosenAreas reads the consent form's area choice: "" = all areas,
// otherwise one of the user's areas (checked, so a forged value cannot
// create a token limited to an area that does not exist).
func (h *Handler) chosenAreas(c fiber.Ctx) ([]string, error) {
	area := c.FormValue("area")
	if area == "" {
		return nil, nil
	}
	areas, err := h.areas.Areas(c.Context())
	if err != nil {
		return nil, err
	}
	if !areascope.Contains(areas, area) {
		return nil, errx.Validation("unknown area")
	}
	// Store the spelling projects use, not the posted one.
	return []string{areascope.Canonical(area, areas)}, nil
}
