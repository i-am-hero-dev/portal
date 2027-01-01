// Package attachment — handler.go: upload (file pick or clipboard paste),
// the panel on the task page, serving the file, delete.
package attachment

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

// TaskChecker confirms a task exists for the caller and returns the id of
// the project it belongs to.
type TaskChecker func(ctx context.Context, taskID string) (bson.ObjectID, error)

// ProjectChecker confirms a project exists for the caller (tenant and
// token areas apply); project files are only reachable through it.
type ProjectChecker func(ctx context.Context, projectID string) error

// Handler serves attachment routes on the protected group.
type Handler struct {
	svc          *Service
	taskCheck    TaskChecker
	projectCheck ProjectChecker
}

// NewHandler creates the handler. The checkers may be nil only for the
// public upload route, which does not use them.
func NewHandler(svc *Service, taskCheck TaskChecker, projectCheck ProjectChecker) *Handler {
	return &Handler{svc: svc, taskCheck: taskCheck, projectCheck: projectCheck}
}

// RegisterPublicRoutes mounts the one-time upload endpoint; the token in
// the URL is the credential, so it needs no session or API token.
func (h *Handler) RegisterPublicRoutes(r fiber.Router) {
	r.Post("/uploads/:token", h.uploadWithLink)
	h.registerDirectLinkRoutes(r)
	r.Get("/downloads/:token", h.downloadWithLink)
}

// uploadWithLink accepts one file as multipart field "file" or as the raw
// request body (curl --data-binary @shot.png).
func (h *Handler) uploadWithLink(c fiber.Ctx) error {
	name, data, err := readOne(c)
	if err != nil {
		return err
	}
	a, err := h.svc.AddWithLink(c.Context(), c.Params("token"), name, data)
	if err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(uploadOut{ID: a.ID.Hex(), Name: a.Name, Size: a.Size, ContentType: a.ContentType})
}

type uploadOut struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Size        int    `json:"size"`
	ContentType string `json:"content_type"`
}

// readOne reads the first "file" part, or the raw body.
func readOne(c fiber.Ctx) (name string, data []byte, err error) {
	if form, err := c.MultipartForm(); err == nil && len(form.File["file"]) > 0 {
		fh := form.File["file"][0]
		if fh.Size > MaxSize {
			return "", nil, ErrTooBig
		}
		f, err := fh.Open()
		if err != nil {
			return "", nil, fmt.Errorf("open upload: %w", err)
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

// RegisterRoutes mounts the routes.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/attachments", h.panel)
	r.Post("/tasks/:id/attachments", h.upload)
	r.Get("/projects/:id/attachments", h.projectPanel)
	r.Post("/projects/:id/attachments", h.projectUpload)
	h.registerDirectBrowserRoutes(r)
	r.Get("/attachments/:id", h.serve)
	r.Get("/attachments/:id/preview", h.preview)
	r.Delete("/attachments/:id", h.remove)
}

// taskOID checks the task and returns its id and its project's id.
func (h *Handler) taskOID(c fiber.Ctx) (task, project bson.ObjectID, err error) {
	id := c.Params("id")
	project, err = h.taskCheck(c.Context(), id)
	if err != nil {
		return task, project, err
	}
	task, err = bson.ObjectIDFromHex(id)
	return task, project, err
}

// render writes a task's panel. The project's file count goes on a dim
// line linking to the project page, so the task shows that a transcript
// exists without copying it.
func (h *Handler) render(c fiber.Ctx, taskID, projectID bson.ObjectID) error {
	items, err := h.svc.List(c.Context(), taskID)
	if err != nil {
		return err
	}
	v := PanelView{Title: "Attachments", BaseURL: "/tasks/" + taskID.Hex() + "/attachments", Direct: h.svc.SupportsDirectUploads()}
	if projectID != (bson.ObjectID{}) {
		if v.ProjectFiles, err = h.svc.CountForProject(c.Context(), projectID); err != nil {
			return err
		}
		v.ProjectURL = "/projects/" + projectID.Hex()
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return Panel(v, items).Render(c.Context(), c)
}

func (h *Handler) panel(c fiber.Ctx) error {
	oid, pid, err := h.taskOID(c)
	if err != nil {
		return err
	}
	return h.render(c, oid, pid)
}

// upload takes one or more "file" parts (multipart form).
func (h *Handler) upload(c fiber.Ctx) error {
	oid, pid, err := h.taskOID(c)
	if err != nil {
		return err
	}
	err = eachUpload(c, func(name string, data []byte) error {
		_, aerr := h.svc.Add(c.Context(), oid, name, data)
		return aerr
	})
	if err != nil {
		return err
	}
	return h.render(c, oid, pid)
}

// eachUpload reads every "file" part of a multipart request and hands it
// to add; shared by task and project uploads.
func eachUpload(c fiber.Ctx, add func(name string, data []byte) error) error {
	form, err := c.MultipartForm()
	if err != nil {
		return errx.Validation("send the file as multipart form field \"file\"")
	}
	files := form.File["file"]
	if len(files) == 0 {
		return errx.Validation("no file in the request")
	}
	for _, fh := range files {
		if fh.Size > MaxSize {
			return ErrTooBig
		}
		f, err := fh.Open()
		if err != nil {
			return fmt.Errorf("open upload: %w", err)
		}
		data, err := io.ReadAll(io.LimitReader(f, MaxSize+1))
		_ = f.Close() //nolint:errcheck // read-only multipart part; nothing to flush
		if err != nil {
			return fmt.Errorf("read upload: %w", err)
		}
		if err := add(fh.Filename, data); err != nil {
			return err
		}
	}
	return nil
}

// authorize checks the caller may see this attachment: the project (for a
// project file) or the task (for a task file) must exist for the caller.
// Both checks go through the area-scoped project and task services, so a
// token limited to one area gets 404 for files of other areas even when it
// knows the attachment id.
func (h *Handler) authorize(c fiber.Ctx, a *Attachment) error {
	if a.ProjectID != (bson.ObjectID{}) {
		return h.projectCheck(c.Context(), a.ProjectID.Hex())
	}
	_, err := h.taskCheck(c.Context(), a.TaskID.Hex())
	return err
}

// serve returns the file. Images show inline; text and documents always
// download (a .md or .pdf opened on our origin is not worth the risk). The
// type was decided on upload (types.go); nosniff + a no-script sandbox CSP
// make sure the browser never treats the bytes as anything else.
func (h *Handler) serve(c fiber.Ctx) error {
	a, err := h.svc.Get(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	if err := h.authorize(c, a); err != nil {
		return err
	}
	// R2-stored: the tenant check above passed; send the browser to a
	// short-lived presigned link (the bucket itself is private).
	if link, err := h.svc.URL(c.Context(), a); err != nil {
		return err
	} else if link != "" {
		c.Set("Cache-Control", "private, no-store")
		return c.Redirect().Status(fiber.StatusFound).To(link)
	}
	c.Set("Content-Type", a.ContentType)
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; sandbox")
	c.Set("Cache-Control", "private, max-age=86400")
	disp := "inline"
	if c.Query("download") == "1" || a.Kind() != KindImage {
		disp = "attachment"
	}
	c.Set("Content-Disposition", fmt.Sprintf(`%s; filename="%s"`, disp, strings.ReplaceAll(a.Name, `"`, "")))
	return c.Send(a.Data)
}

func (h *Handler) remove(c fiber.Ctx) error {
	a, err := h.svc.Get(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	if err = h.authorize(c, a); err != nil {
		return err
	}
	if _, err = h.svc.Delete(c.Context(), c.Params("id")); err != nil {
		return err
	}
	if a.ProjectID != (bson.ObjectID{}) {
		return h.renderProject(c, a.ProjectID)
	}
	// Re-render the task's panel; its project line needs the task's project.
	pid, err := h.taskCheck(c.Context(), a.TaskID.Hex())
	if err != nil {
		return err
	}
	return h.render(c, a.TaskID, pid)
}
