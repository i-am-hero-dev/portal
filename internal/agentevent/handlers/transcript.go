package handlers

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/errx"
)

// TranscriptHandler serves POST /api/v1/agent-sessions/transcript, where the
// Stop hook uploads the compact transcript of a session.
type TranscriptHandler struct {
	svc agentevent.TranscriptWriter
}

// NewTranscript creates the handler.
func NewTranscript(svc agentevent.TranscriptWriter) *TranscriptHandler {
	return &TranscriptHandler{svc: svc}
}

// RegisterRoutes registers the API on the protected group (the Bearer token
// middleware has set tenant and area scope by then).
func (h *TranscriptHandler) RegisterRoutes(r fiber.Router) {
	r.Post("/api/v1/agent-sessions/transcript", h.upload)
}

// TranscriptResponse is the answer to a stored transcript.
type TranscriptResponse struct {
	Stored bool `json:"stored"`
	Turns  int  `json:"turns"`
	// Linked is true when the session worked on a task (kept for good).
	Linked bool `json:"linked"`
}

func (h *TranscriptHandler) upload(c fiber.Ctx) error {
	// Request().Body() is the body as sent. c.Body() would inflate a gzip
	// body without any size limit, which is what a zip bomb needs.
	raw := c.Request().Body()
	body, err := inflate(raw, c.Get(fiber.HeaderContentEncoding))
	if err != nil {
		return err
	}
	var in model.TranscriptInput
	if json.Unmarshal(body, &in) != nil {
		return errx.Validation("body must be the transcript JSON object")
	}
	machine := model.Truncate(strings.TrimSpace(c.Get(MachineHeader)), model.MaxMachineLen)
	res, err := h.svc.Save(c.Context(), &in, machine)
	if err != nil {
		return err
	}
	return c.Status(http.StatusAccepted).JSON(TranscriptResponse{Stored: true, Turns: res.Turns, Linked: res.Linked})
}

// inflate returns the JSON body. Only "gzip" (or no encoding) is accepted;
// the DECOMPRESSED size is capped by reading at most MaxTranscriptBytes+1
// bytes, so a small body that expands to gigabytes costs 8 MB, not memory.
func inflate(raw []byte, encoding string) ([]byte, error) {
	var r io.Reader = bytes.NewReader(raw)
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "", "identity":
	case "gzip":
		gz, err := gzip.NewReader(r)
		if err != nil {
			return nil, errx.Validation("body is not valid gzip")
		}
		defer func() { _ = gz.Close() }() // reading from memory: Close cannot fail in a way that matters
		r = gz
	default:
		return nil, fiber.NewError(http.StatusUnsupportedMediaType, "Content-Encoding must be gzip or absent")
	}
	out, err := io.ReadAll(io.LimitReader(r, model.MaxTranscriptBytes+1))
	if err != nil {
		return nil, errx.Validation("body is not valid gzip")
	}
	if len(out) > model.MaxTranscriptBytes {
		return nil, fiber.NewError(http.StatusRequestEntityTooLarge, "transcript is larger than 8 MB after decompression")
	}
	return out, nil
}
