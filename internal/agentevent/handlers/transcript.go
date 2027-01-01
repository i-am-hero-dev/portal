package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
)

// TranscriptUploadPath is the Stop hook transcript upload endpoint.
const TranscriptUploadPath = "/api/v1/agent-sessions/transcript"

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
	r.Post(TranscriptUploadPath, h.upload)
	r.Post(model.TranscriptDeltaPath, h.uploadDelta)
}

// TranscriptResponse is the answer to a stored transcript.
type TranscriptResponse struct {
	Stored bool `json:"stored"`
	// Turns is how many turns are stored; absent while the cleaning job has
	// not run yet.
	Turns int `json:"turns,omitempty"`
	// Linked is true when the session worked on a task (kept for good).
	Linked bool `json:"linked"`
}

func (h *TranscriptHandler) upload(c fiber.Ctx) error {
	// Request().Body() is the body as sent. c.Body() would inflate a gzip
	// body without any size limit, which is what a zip bomb needs.
	raw := c.Request().Body()
	isGzip, err := isGzipEncoding(c.Get(fiber.HeaderContentEncoding))
	if err != nil {
		return err
	}
	machine := model.Truncate(strings.TrimSpace(c.Get(MachineHeader)), model.MaxMachineLen)
	res, err := h.svc.Accept(c.Context(), raw, isGzip, machine)
	if errors.Is(err, model.ErrBodyTooLarge) {
		return fiber.NewError(http.StatusRequestEntityTooLarge, "transcript is larger than 8 MB after decompression")
	}
	if err != nil {
		return err
	}
	return c.Status(http.StatusAccepted).JSON(TranscriptResponse{Stored: true, Turns: res.Turns, Linked: res.Linked})
}

func (h *TranscriptHandler) uploadDelta(c fiber.Ctx) error {
	svc, ok := h.svc.(agentevent.TranscriptDeltaWriter)
	if !ok {
		return fiber.ErrNotFound
	}
	count, err := strconv.Atoi(c.Get(model.TranscriptIndexHeader))
	digest := c.Get(model.TranscriptDigestHeader)
	if err != nil || count <= 0 || count >= model.MaxTurns || len(digest) != 64 {
		return fiber.NewError(http.StatusUnprocessableEntity, "invalid transcript prefix")
	}
	gzip, err := isGzipEncoding(c.Get(fiber.HeaderContentEncoding))
	if err != nil {
		return err
	}
	machine := model.Truncate(strings.TrimSpace(c.Get(MachineHeader)), model.MaxMachineLen)
	res, conflict, err := svc.AcceptDelta(c.Context(), c.Request().Body(), gzip, machine, model.TranscriptCursor{Count: count, Digest: digest})
	if err != nil {
		return err
	}
	if conflict != nil {
		return c.Status(http.StatusConflict).JSON(conflict)
	}
	return c.Status(http.StatusAccepted).JSON(TranscriptResponse{Stored: true, Turns: res.Turns, Linked: res.Linked})
}

// isGzipEncoding accepts only "gzip" or no encoding.
func isGzipEncoding(encoding string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "", "identity":
		return false, nil
	case "gzip":
		return true, nil
	}
	return false, fiber.NewError(http.StatusUnsupportedMediaType, "Content-Encoding must be gzip or absent")
}
