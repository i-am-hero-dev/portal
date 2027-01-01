package feedback

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/gofiber/fiber/v3"

	authmw "iamhero.dev/internal/auth/middleware"

	"iamhero.dev/pkg/errx"
)

// The web Feedback dialog (HERO-134): from any page a person writes (or
// dictates) what to fix or add and may paste screenshots. It becomes a
// feedback report like an agent's send_feedback, with the page path.

func (h *Handler) registerSendRoutes(r fiber.Router) {
	r.Post("/feedback", h.send)
	r.Get("/feedback/images/:id", h.image)
}

// send stores the report and answers with a line for the dialog. A refusal
// (empty text, bad screenshot) is that line too, status 200, so htmx swaps
// it and the typed text stays in the form.
func (h *Handler) send(c fiber.Ctx) error {
	title, body := splitText(c.FormValue("text"))
	if title == "" {
		return sendResult(c, false, "write what to fix or add first")
	}
	files, err := formImages(c)
	if err != nil {
		return sendResult(c, false, err.Error())
	}
	it, err := h.svc.Send(c.Context(), Input{Kind: c.FormValue("kind"), Title: title, Body: body, Page: c.FormValue("page"), Tool: "web", Reporter: h.personName(c)})
	if err == nil {
		err = h.svc.AddImages(c.Context(), it, files)
	}
	var e *errx.Error
	if errors.As(err, &e) {
		return sendResult(c, false, e.Error())
	}
	if err != nil {
		return err
	}
	c.Set("HX-Trigger", "feedback-sent")
	msg := "Thanks, saved. You will see the answer in Settings → Feedback."
	if len(files) > 0 {
		msg = fmt.Sprintf("Thanks, saved with %d screenshot(s). You will see the answer in Settings → Feedback.", len(files))
	}
	return sendResult(c, true, msg)
}

func sendResult(c fiber.Ctx, ok bool, msg string) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return SendResult(ok, msg).Render(c.Context(), c)
}

// formImages reads the pasted or picked screenshots ("files"), refusing too
// many or too large ones before reading them.
func formImages(c fiber.Ctx) ([][]byte, error) {
	form, err := c.MultipartForm()
	if err != nil {
		return nil, nil //nolint:nilerr // a form without files is not multipart: no screenshots
	}
	heads := form.File["files"]
	if len(heads) > MaxImages {
		return nil, fmt.Errorf("at most %d screenshots", MaxImages)
	}
	out := make([][]byte, 0, len(heads))
	var total int64
	for i, fh := range heads {
		// The hub takes at most 6 MB per request, so 5 MB is the budget for
		// all screenshots together.
		if total += fh.Size; total > MaxImageBytes {
			return nil, fmt.Errorf("screenshots are over 5 MB together (at screenshot %d)", i+1)
		}
		f, err := fh.Open()
		if err != nil {
			return nil, fmt.Errorf("read screenshot %d", i+1)
		}
		data, err := io.ReadAll(io.LimitReader(f, MaxImageBytes+1))
		_ = f.Close() //nolint:errcheck // read-only multipart part
		if err != nil {
			return nil, fmt.Errorf("read screenshot %d", i+1)
		}
		out = append(out, data)
	}
	return out, nil
}

// splitText: the first line is the title (max 200), the rest the body; a
// long first line is cut and the whole text kept as the body.
func splitText(text string) (title, body string) {
	text = strings.TrimSpace(text)
	first, rest, _ := strings.Cut(text, "\n")
	title, body = strings.TrimSpace(first), strings.TrimSpace(rest)
	if r := []rune(title); len(r) > maxTitle {
		title, body = string(r[:maxTitle-1])+"…", text
	}
	return title, body
}

// image sends a screenshot to its reporter's account or to a developer.
// Stored images are sniffed rasters; still served as plain images only.
func (h *Handler) image(c fiber.Ctx) error {
	ct, data, err := h.svc.Image(c.Context(), c.Params("id"), h.developer(c) != "")
	if err != nil {
		return err
	}
	c.Set("Content-Type", ct)
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	c.Set("Cache-Control", "private, max-age=3600")
	return c.Send(data)
}

// personName is the signed-in person's email, shown as the reporter ("" if
// it cannot be read: the report then names the account id).
func (h *Handler) personName(c fiber.Ctx) string {
	uid := authmw.GetUserIDFromSession(c)
	if uid == "" || h.email == nil {
		return ""
	}
	addr, err := h.email(c.Context(), uid)
	if err != nil {
		return ""
	}
	return addr
}
