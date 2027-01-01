package page

import (
	"context"
	"fmt"
	"io"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/entitlements"
)

// TaskChecker confirms a task exists for the caller (tenant and token areas
// apply, as for attachments) and returns its current key, which the answers
// bridge on the task page puts into its URLs.
type TaskChecker func(ctx context.Context, taskID string) (key string, err error)

// TaskByKey finds a task of the caller by its key (same scoping) and returns its id.
type TaskByKey func(ctx context.Context, key string) (bson.ObjectID, error)

// Handler serves the hub side of pages: the one-time upload route and the
// Pages panel of the task page. The pages host itself is host.go.
type Handler struct {
	svc       *Service
	taskCheck TaskChecker
	taskByKey TaskByKey // answers routes; nil: they answer 404
	// usage reads the account's storage use for the Pages panel; nil hides the line.
	usage UsageReader
	// pagesOrigin is https://iamhero.page, where task pages live.
	pagesOrigin string
	// publicOrigin is the site of public pages; "" = the same as pagesOrigin.
	publicOrigin string
}

// NewHandler creates the handler. taskCheck may be nil only for the public
// upload route, which does not use it.
func NewHandler(svc *Service, taskCheck TaskChecker, pagesOrigin string) *Handler {
	return &Handler{svc: svc, taskCheck: taskCheck, pagesOrigin: pagesOrigin}
}

// WithTaskByKey enables the answers routes, which are addressed by task key.
func (h *Handler) WithTaskByKey(fn TaskByKey) *Handler {
	h.taskByKey = fn
	return h
}

// UsageReader is what the Pages panel needs to show how much of the plan's
// storage cap is used; *entitlements.Service implements it.
type UsageReader interface {
	Usage(ctx context.Context) (*entitlements.Usage, error)
}

// WithUsage shows the storage line (used of cap) in the Pages panel.
func (h *Handler) WithUsage(u UsageReader) *Handler {
	h.usage = u
	return h
}

// PublicURL is the address a page is opened on: /q/<slug> for a task page,
// /p/<slug> for a public page.
func PublicURL(pagesOrigin string, p *Page) string {
	if p.Kind == KindPublic {
		return pagesOrigin + "/p/" + p.Slug
	}
	return pagesOrigin + "/q/" + p.Slug
}

// FrameURL is the address the hub puts in an iframe: the page's own address
// with the mark that keeps old browsers (no Sec-Fetch-Dest) from being given
// the wrapper inside the frame.
func FrameURL(pagesOrigin string, p *Page) string {
	return PublicURL(pagesOrigin, p) + frameQuery(p)
}

// RegisterPublicRoutes mounts the one-time upload endpoint; the token in the
// URL is the credential, so it needs no session or API token.
func (h *Handler) RegisterPublicRoutes(r fiber.Router) {
	r.Post("/page-uploads/:token", h.upload)
	h.registerStagedUpload(r)
}

// RegisterRoutes mounts the panel routes on the protected group.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/pages", h.panel)
	r.Get("/tasks/:id/pages/answers-log", h.answerLog)
	r.Get("/pages/:id/frame", h.frame)
	r.Delete("/pages/:id", h.remove)
	r.Get("/t/:key/pages/:id", h.full)
	r.Get("/t/:key/pages/:id/answers", h.getAnswers)
	r.Post("/t/:key/pages/:id/answers", h.postAnswer)
	r.Post("/t/:key/pages/:id/fields", h.postFields)
	h.registerPublicManage(r)
}

// UploadOut is the answer to a successful upload.
type UploadOut struct {
	PageID string `json:"page_id"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Size   int    `json:"size"`
	// Version is 1 for a new page and goes up each time an upload replaced it.
	Version int `json:"version"`
}

// upload accepts one file as multipart field "file" or as the raw request
// body (curl --data-binary @page.html "<url>?name=page.html").
func (h *Handler) upload(c fiber.Ctx) error {
	name, data, err := readOne(c)
	if err != nil {
		return err
	}
	p, err := h.svc.CreateWithLink(c.Context(), c.Params("token"), name, data)
	if err != nil {
		return err
	}
	status := fiber.StatusCreated
	if p.Version > 1 {
		status = fiber.StatusOK // the content of an existing page was replaced
	}
	return c.Status(status).JSON(UploadOut{PageID: p.ID.Hex(), Title: p.Title, URL: PublicURL(h.originOf(p), p), Size: p.Size, Version: p.Version})
}

// readOne reads the first "file" part, or the raw body.
func readOne(c fiber.Ctx) (name string, data []byte, err error) {
	if form, ferr := c.MultipartForm(); ferr == nil && len(form.File["file"]) > 0 {
		fh := form.File["file"][0]
		if fh.Size > MaxSize {
			return "", nil, ErrTooBig
		}
		f, oerr := fh.Open()
		if oerr != nil {
			return "", nil, fmt.Errorf("open upload: %w", oerr)
		}
		defer func() { _ = f.Close() }() //nolint:errcheck // read-only multipart part
		data, err = io.ReadAll(io.LimitReader(f, MaxSize+1))
		if err != nil {
			return "", nil, fmt.Errorf("read upload: %w", err)
		}
		return fh.Filename, data, nil
	}
	body := c.Body()
	if len(body) > MaxSize {
		return "", nil, ErrTooBig
	}
	return c.Query("name"), append([]byte(nil), body...), nil
}
