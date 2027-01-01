// Package assistant — handler.go: the Assistant tab of the task side
// sheet (GET renders the conversation, POST runs a turn and streams it).
package assistant

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/pkg/errx"
)

// Handler serves the assistant routes on the protected (session) group.
type Handler struct{ svc *Service }

// NewHandler creates the handler.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// RegisterRoutes mounts the routes.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/assistant", h.panel)
	r.Post("/tasks/:id/assistant", h.turn)
	if h.svc.projects != nil {
		r.Get("/projects/:id/goals/chat", h.goalsPanel)
		r.Post("/projects/:id/goals/chat", h.goalsTurn)
	}
}

func (h *Handler) panel(c fiber.Ctx) error {
	oid, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return errx.NotFound("task not found")
	}
	if _, terr := h.svc.tasks.GetByID(c.Context(), oid.Hex()); terr != nil {
		return terr
	}
	msgs, err := h.svc.Store().List(c.Context(), oid)
	if err != nil {
		return err
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	return Panel(PanelData{TaskID: oid.Hex(), Messages: msgs, Enabled: h.svc.Enabled(), DirectFiles: h.svc.directFiles()}).Render(c.Context(), c)
}

// readUploads reads the "file" parts and "upload" tokens of a multipart message; a plain
// urlencoded message has none. Size and type are checked by the service.
func readUploads(c fiber.Ctx) ([]Upload, error) {
	form, err := c.MultipartForm()
	if err != nil {
		return nil, nil //nolint:nilerr // urlencoded form: no files
	}
	parts, tokens := form.File["file"], form.Value["upload"]
	if len(parts)+len(tokens) > MaxFiles {
		return nil, errx.Validation(fmt.Sprintf("attach at most %d files to one message", MaxFiles))
	}
	out := make([]Upload, 0, len(parts)+len(tokens))
	for _, token := range tokens {
		if token != "" {
			out = append(out, Upload{Token: token})
		}
	}
	for _, fh := range parts {
		if fh.Size == 0 {
			continue // empty part when nothing was picked
		}
		if fh.Size > MaxFilesBytes {
			return nil, attachment.Refused(fh.Filename, attachment.ErrTooBig)
		}
		f, oerr := fh.Open()
		if oerr != nil {
			return nil, fmt.Errorf("open upload: %w", oerr)
		}
		data, rerr := io.ReadAll(io.LimitReader(f, MaxFilesBytes+1))
		_ = f.Close() //nolint:errcheck // read-only multipart part
		if rerr != nil {
			return nil, fmt.Errorf("read upload: %w", rerr)
		}
		out = append(out, Upload{Name: fh.Filename, Data: data})
	}
	return out, nil
}

// line is one streamed message for the browser (rendered with textContent).
type line struct {
	Role  string `json:"role"`
	Text  string `json:"text,omitempty"`
	Tool  string `json:"tool,omitempty"`
	Input string `json:"input,omitempty"`
}

// turnInput returns the id of the path and the message of the form as copies: a
// turn runs in the stream's goroutine and goes on when the client leaves, while
// the request's buffer is used for the next request.
func turnInput(c fiber.Ctx) (id, text string) {
	return strings.Clone(c.Params("id")), strings.Clone(c.FormValue("message"))
}

// turn runs one turn and streams NDJSON lines; validation errors that
// happen before the stream starts are normal 4xx answers.
func (h *Handler) turn(c fiber.Ctx) error {
	taskID, text := turnInput(c)
	if !h.svc.Enabled() {
		return ErrOff
	}
	ups, err := readUploads(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	return stream(c, func(emit func(*Message)) error {
		return h.svc.Turn(ctx, taskID, text, ups, emit)
	})
}

// stream answers with NDJSON lines while run emits messages; an error
// becomes a last "error" line (internal errors are not shown as is).
func stream(c fiber.Ctx, run func(emit func(*Message)) error) error {
	c.Set("Content-Type", "application/x-ndjson")
	c.Set("Cache-Control", "no-store")
	c.Set("X-Accel-Buffering", "no")
	return c.SendStreamWriter(func(w *bufio.Writer) {
		send := func(l line) {
			b, merr := json.Marshal(l)
			if merr != nil {
				return
			}
			_, _ = w.Write(append(b, '\n')) //nolint:errcheck // a closed stream ends the turn via ctx
			_ = w.Flush()                   //nolint:errcheck // same
		}
		err := run(func(m *Message) {
			send(line{Role: m.Role, Text: m.Text, Tool: m.Tool, Input: m.Input})
		})
		if err != nil {
			msg := "the assistant failed"
			var de *errx.Error
			if errors.As(err, &de) && de.Kind() != errx.KindInternal {
				msg = de.Error()
			}
			send(line{Role: RoleError, Text: msg})
		}
	})
}
