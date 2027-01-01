package repofile

import (
	"context"
	"fmt"
	"html/template"
	"path"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// TaskCheck returns a task that the caller may see. It goes
// through the task service, so a key limited to one area gets 404 elsewhere.
type TaskCheck func(ctx context.Context, taskID string) (*model.Task, error)

// Copies is what the handler needs of the Service.
type Copies interface {
	// Get returns one readable file that t links to now.
	Get(ctx context.Context, t *model.Task, id string) (*File, error)
	Bytes(ctx context.Context, f *File) ([]byte, error)
	// Open returns the file that a download link is for, and the context of its tenant.
	Open(ctx context.Context, token string) (context.Context, *File, error)
}

var _ Copies = (*Service)(nil)

// Handler serves the stored copies.
type Handler struct {
	svc   Copies
	check TaskCheck
}

// NewHandler creates the handler. check may be nil for the public route only.
func NewHandler(svc Copies, check TaskCheck) *Handler { return &Handler{svc: svc, check: check} }

// RegisterRoutes mounts the routes of the task page.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/repo-files/:file", h.show)
	r.Get("/tasks/:id/repo-files/:file/preview", h.preview)
}

// RegisterPublicRoutes mounts the download by a sealed link, which is the
// credential, so it needs no session.
func (h *Handler) RegisterPublicRoutes(r fiber.Router) {
	r.Get("/downloads/repo-file/:token", h.download)
}

func (h *Handler) file(c fiber.Ctx) (*File, error) {
	t, err := h.check(c.Context(), c.Params("id"))
	if err != nil {
		return nil, err
	}
	return h.svc.Get(c.Context(), t, c.Params("file"))
}

// fileCSP is for bytes from a repo that open on our own origin. An SVG can carry
// a script: inside <img> a browser never runs it, and opened by itself it meets
// this policy, which allows nothing but its own styles and embedded pictures.
const fileCSP = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; sandbox"

// show sends a picture to be shown and anything else as a download.
func (h *Handler) show(c fiber.Ctx) error {
	f, err := h.file(c)
	if err != nil {
		return err
	}
	data, err := h.svc.Bytes(c.Context(), f)
	if err != nil {
		return err
	}
	c.Set("Cache-Control", "private, max-age=86400")
	return send(c, f, data, f.Kind == KindImage)
}

func (h *Handler) download(c fiber.Ctx) error {
	ctx, f, err := h.svc.Open(c.Context(), c.Params("token"))
	if err != nil {
		return err
	}
	data, err := h.svc.Bytes(ctx, f)
	if err != nil {
		return err
	}
	c.Set("Cache-Control", "no-store")
	return send(c, f, data, false)
}

// send is the only place where the bytes leave: the type was decided when the
// file was stored, and the browser may not guess another.
func send(c fiber.Ctx, f *File, data []byte, inline bool) error {
	disp := "attachment"
	if inline {
		disp = "inline"
	}
	c.Set("Content-Type", f.ContentType)
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Content-Security-Policy", fileCSP)
	c.Set("Content-Disposition", fmt.Sprintf(`%s; filename="%s"`, disp, headerName(f.Path)))
	return c.Send(data)
}

// headerName is the file's name with only characters that are safe in a header.
func headerName(p string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, path.Base(p))
}

var errNoPreview = errx.Validation("only markdown files have a preview")

// preview sends a rendered document as a fragment.
func (h *Handler) preview(c fiber.Ctx) error {
	f, err := h.file(c)
	if err != nil {
		return err
	}
	if f.Kind != KindMarkdown {
		return errNoPreview
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return Markdown(f, template.HTML(f.HTML)).Render(c.Context(), c) //nolint:gosec // stored by render (preview.go), from pkg/markdown only
}
