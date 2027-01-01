package access

import (
	"fmt"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/access/views"
	"iamhero.dev/internal/apitoken"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/usersession"
	"iamhero.dev/pkg/areascope"
)

// page renders the three cards. An area-limited sign-in gets the Browsers
// card only (its own browser): computers and tokens are blocked for it, so
// they are neither read nor drawn.
func (h *Handler) page(c fiber.Ctx) error {
	data, err := h.data(c)
	if err != nil {
		return err
	}
	return render(c, views.AccessPage(data, views.CodeData{}))
}

// lists answers a live card, which takes itself from the three.
func (h *Handler) lists(c fiber.Ctx) error {
	data, err := h.data(c)
	if err != nil {
		return err
	}
	return render(c, views.AccessLists(data))
}

func (h *Handler) data(c fiber.Ctx) (views.PageData, error) {
	data := views.PageData{Limited: areascope.From(c.Context()) != nil}
	var err error
	if data.Browsers, err = h.browserRows(c); err != nil {
		return data, err
	}
	if !data.Limited {
		all, err := h.cfg.Tokens.List(c.Context())
		if err != nil {
			return data, fmt.Errorf("list tokens: %w", err)
		}
		data.Computers, data.Tokens = splitTokens(all)
	}
	return data, nil
}

// splitTokens separates the tokens `iamhero login` minted (Computers) from
// the rest (API tokens): no token is in both lists.
func splitTokens(all []*tokenmodel.Token) (computers, others []*tokenmodel.Token) {
	for _, t := range all {
		if t.Purpose == apitoken.PurposeComputer {
			computers = append(computers, t)
		} else {
			others = append(others, t)
		}
	}
	return computers, others
}

// browserRows lists the sessions, newest first, the current one marked. An
// area-limited session sees only itself: it must not learn about, or end,
// the owner's other devices.
func (h *Handler) browserRows(c fiber.Ctx) ([]views.SessionRow, error) {
	recs, err := h.cfg.Sessions.List(c.Context())
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	info := usersession.InfoFrom(c.Context())
	limited := areascope.From(c.Context()) != nil
	rows := make([]views.SessionRow, 0, len(recs))
	for _, r := range recs {
		current := info != nil && info.RowID == r.ID
		if limited && !current {
			continue
		}
		rows = append(rows, views.SessionRow{
			ID: r.ID, Label: r.Label, IP: r.IP, Method: r.Method, Areas: r.Areas, Current: current,
			Created: r.CreatedAt.UTC().Format("2006-01-02 15:04"), LastSeen: r.LastSeenAt.UTC().Format("2006-01-02 15:04"),
			Expires: r.ExpiresAt.UTC().Format("2006-01-02 15:04"),
		})
	}
	return rows, nil
}
