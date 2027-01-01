// Package attachment — preview.go shows a text attachment on the task page:
// Markdown rendered by pkg/markdown (safe: no raw HTML, dangerous links
// dropped, external links open in a new tab), other text as an escaped
// <pre>. Agents write these files, so nothing here trusts the content.
package attachment

import (
	"context"
	"errors"
	"strings"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/markdown"
)

// errNotText is returned when a preview is asked for an image or document.
var errNotText = errx.Validation("only text attachments have a preview")

// Bytes returns the attachment's content, from MongoDB or R2.
func (s *Service) Bytes(ctx context.Context, a *Attachment) ([]byte, error) {
	if a.Key == "" {
		return a.Data, nil
	}
	if s.blobs == nil {
		return nil, errors.New("attachment is in R2 but R2 is not configured")
	}
	immutable := a.SHA256
	if immutable == "" {
		immutable = a.Key
	}
	return s.cache.Read(ctx, a.TenantID+":"+immutable, func(ctx context.Context) ([]byte, error) {
		return s.blobs.Get(ctx, a.Key)
	})
}

// previewHTML renders text for the page. Markdown goes through the safe
// renderer; on a render error (or for plain text) the text is escaped by
// templ inside <pre>.
func previewHTML(a *Attachment, data []byte) templ.Component {
	text := string(data)
	var hlTask, hlTarget string
	if !a.TaskID.IsZero() {
		hlTask, hlTarget = a.TaskID.Hex(), "attachment:"+a.ID.Hex()
	}
	if strings.HasPrefix(a.ContentType, "text/markdown") {
		if html, err := markdown.RenderToHTML(text); err == nil {
			return Preview(html, "", hlTask, hlTarget)
		}
	}
	return Preview("", text, hlTask, hlTarget)
}

// preview handles GET /attachments/:id/preview (an htmx fragment).
func (h *Handler) preview(c fiber.Ctx) error {
	a, err := h.svc.Get(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	if err = h.authorize(c, a); err != nil {
		return err
	}
	if a.Kind() != KindText {
		return errNotText
	}
	data, err := h.svc.Bytes(c.Context(), a)
	if err != nil {
		return err
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return previewHTML(a, data).Render(c.Context(), c)
}
