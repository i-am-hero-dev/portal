package vault

import (
	"context"

	"github.com/gofiber/fiber/v3"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// TaskFinder loads a task the signed-in person may see (task.Service).
type TaskFinder interface {
	GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
}

// OpenHandler is the web "open" of a vault: link on a task (HERO-122).
type OpenHandler struct {
	svc   *Service
	tasks TaskFinder
}

// NewOpenHandler wires the service and the task lookup.
func NewOpenHandler(svc *Service, tasks TaskFinder) *OpenHandler {
	return &OpenHandler{svc: svc, tasks: tasks}
}

// RegisterRoutes mounts GET /vault/open on the protected group.
func (h *OpenHandler) RegisterRoutes(r fiber.Router) { r.Get("/vault/open", h.open) }

// open mints a link for ref on the task and redirects to the vault's proxy.
// The ref must be one of the task's own links, so the page cannot be used to
// sign any path of the vault. A refusal (offline, disabled, not found) is a
// page that says why and what
// to do; it is shown inside the app with links back to the task and to
// Profile → Vaults.
func (h *OpenHandler) open(c fiber.Ctx) error {
	if !fromOwnSite(c.Get("Sec-Fetch-Site")) {
		return errx.Forbidden("open vault links from the task page")
	}
	ctx := c.Context()
	ref := c.Query("ref")
	t, err := h.tasks.GetByID(ctx, c.Query("task"))
	if err == nil {
		err = CheckLink(t, ref, actor.OwnerOr(ctx, tenant.Get(ctx)))
	}
	var l *Link
	if err == nil {
		l, err = h.svc.Mint(ctx, ref, t.Key, actor.FromContext(ctx, tenant.Get(ctx)).ID)
	}
	if err != nil {
		taskHref := ""
		if t != nil {
			taskHref = "/tasks/" + t.ID.Hex() // ObjectID hex: safe in a path
		}
		c.Set("Content-Type", "text/html; charset=utf-8")
		return OpenErrorPage(err.Error(), taskHref).Render(ctx, c.Status(errx.HTTPStatus(err)))
	}
	c.Set("Referrer-Policy", "no-referrer")
	return c.Redirect().Status(fiber.StatusFound).To(l.URL)
}

// errOthersVault: the member sees the link on the shared task, but the file is
// in the vault of the person who added it.
var errOthersVault = errx.Forbidden("this file is in another member's vault; only they can open it")

// CheckLink allows ref only when it is one of t's links or its source URL and
// person put it there. Seeing a task must not open every file of a vault, and
// a link another member added names a file in their vault, not in person's.
func CheckLink(t *taskmodel.Task, ref, person string) error {
	return findOwnLink(t, ref, person, false)
}

// CheckHumanLink is the stricter test the MCP vault_link tool uses: a link an
// agent added (or the task source, which does not say who wrote it) does not
// count, otherwise an agent could link any vault file and then read it.
func CheckHumanLink(t *taskmodel.Task, ref, person string) error {
	return findOwnLink(t, ref, person, true)
}

func findOwnLink(t *taskmodel.Task, ref, person string, human bool) error {
	others := false
	if !human && t.Source != nil && t.Source.URL == ref {
		if t.VaultRefOf(ref, t.Source.ByPerson, person) {
			return nil
		}
		others = true
	}
	for _, l := range t.Links {
		if l.URL != ref || (human && l.ByAgent) {
			continue
		}
		if t.VaultRefOf(ref, l.ByPerson, person) {
			return nil
		}
		others = true
	}
	if others {
		return errOthersVault
	}
	return errx.NotFound("this vault link is not on the task")
}

// fromOwnSite is the CSRF guard of this GET with a side effect (it mints a
// link): a cross-site page must not be able to trigger it with an <img> or a
// redirect. Browsers send Sec-Fetch-Site; "same-origin" is a click on our
// page, "none" is the person typing the URL. A missing header (curl, very old
// browsers) is allowed: the session cookie is SameSite=Lax and the response
// only redirects to a link for a ref that is on the task anyway.
func fromOwnSite(secFetchSite string) bool {
	switch secFetchSite {
	case "", "same-origin", "none":
		return true
	}
	return false
}
