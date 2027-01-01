package view

import (
	"context"
	"fmt"
	"io"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// FileAdder stores a file for a task (the attachment service).
type FileAdder interface {
	// SupportsDirectUploads: the browser sends files past the hub, and the form
	// brings the tokens of the held files.
	SupportsDirectUploads() bool
	Held(ctx context.Context, token string) (*attachment.Attachment, error)
	Take(ctx context.Context, token string, taskID bson.ObjectID) (*attachment.Attachment, error)
	Add(ctx context.Context, taskID bson.ObjectID, name string, data []byte) (*attachment.Attachment, error)
}

// WithFiles lets the create form carry attachments (HERO-98: on an iPhone
// a screenshot is picked from the library or pasted while creating).
func (h *Handler) WithFiles(f FileAdder) *Handler {
	h.files = f
	return h
}

// formFile is one checked upload of the create form: a held file (token) or
// the bytes that came with the form.
type formFile struct {
	token string
	name  string
	data  []byte
}

// maxCreateFiles bounds one create request.
const maxCreateFiles = 10

// readCreateFiles reads and checks the "upload" tokens and the "file" parts. Everything is checked
// before the task is created, so a bad file fails the whole form with a
// message instead of leaving a task without its screenshot.
func (h *Handler) readCreateFiles(c fiber.Ctx) ([]formFile, error) {
	form, err := c.MultipartForm()
	if err != nil {
		return nil, nil //nolint:nilerr // a plain urlencoded form has no files
	}
	parts, tokens := form.File["file"], form.Value["upload"]
	if len(parts)+len(tokens) > maxCreateFiles {
		return nil, errx.Validation(fmt.Sprintf("attach at most %d files at once", maxCreateFiles))
	}
	out := make([]formFile, 0, len(parts)+len(tokens))
	for _, token := range tokens {
		if h.files == nil {
			return nil, attachment.ErrHeldGone
		}
		a, herr := h.files.Held(c.Context(), token)
		if herr != nil {
			return nil, herr
		}
		out = append(out, formFile{token: token, name: a.Name})
	}
	for _, fh := range parts {
		if fh.Size == 0 {
			continue // the browser sends an empty part when nothing was picked
		}
		if fh.Size > attachment.MaxSize {
			return nil, attachment.Refused(fh.Filename, attachment.ErrTooBig)
		}
		f, oerr := fh.Open()
		if oerr != nil {
			return nil, fmt.Errorf("open upload: %w", oerr)
		}
		data, rerr := io.ReadAll(io.LimitReader(f, attachment.MaxSize+1))
		_ = f.Close() //nolint:errcheck // read-only multipart part
		if rerr != nil {
			return nil, fmt.Errorf("read upload: %w", rerr)
		}
		if cerr := attachment.Check(fh.Filename, data); cerr != nil {
			return nil, cerr
		}
		out = append(out, formFile{name: fh.Filename, data: data})
	}
	return out, nil
}

// attachCreated stores the checked files on the new task. A storage failure
// here is logged, not returned: the task exists and the person lands on it,
// where the attachments panel shows what made it.
func (h *Handler) attachCreated(ctx context.Context, taskID bson.ObjectID, files []formFile) {
	if h.files == nil {
		return
	}
	for _, f := range files {
		var err error
		if f.token != "" {
			_, err = h.files.Take(ctx, f.token, taskID)
		} else {
			_, err = h.files.Add(ctx, taskID, f.name, f.data)
		}
		if err != nil {
			logctx.L(ctx, h.log).Warn("attach on create failed", zap.String("task", taskID.Hex()), zap.String("file", f.name), zap.Error(err))
		}
	}
}
