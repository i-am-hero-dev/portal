// Package handlers exposes POST /api/v1/agent-events, the endpoint Claude
// Code hook scripts post to.
package handlers

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/hubtime"
)

// MaxBodyBytes caps one hook body. Hooks carry tool inputs and outputs, so
// bodies can be large; the script truncates big fields and this is the
// server-side backstop. The hub-wide limit (6 MB) is for attachments.
const MaxBodyBytes = 256 << 10

// MachineHeader names the host the hook ran on.
const MachineHeader = "X-Machine"

// Handler serves the agent-events API.
type Handler struct {
	svc agentevent.Service
}

// New creates the handler.
func New(svc agentevent.Service) *Handler { return &Handler{svc: svc} }

// RegisterRoutes registers the API on the protected group (Bearer tokens are
// turned into a tenant by the token middleware before RequireAuth).
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Post("/api/v1/agent-events", h.ingest)
}

// StoredResponse is the answer to a stored event.
type StoredResponse struct {
	Stored bool `json:"stored"` // false: see agentevent.IngestResult.Dropped
	// TaskKey is set when the event was linked to a task.
	TaskKey string `json:"task_key,omitempty"`
}

func (h *Handler) ingest(c fiber.Ctx) error {
	body := c.Body()
	if len(body) > MaxBodyBytes {
		return fiber.NewError(http.StatusRequestEntityTooLarge, "hook payload is larger than 256 KB")
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil || payload == nil {
		return errx.Validation("body must be the hook JSON object")
	}
	machine := model.Truncate(strings.TrimSpace(c.Get(MachineHeader)), model.MaxMachineLen)
	res, err := h.svc.Ingest(c.Context(), &agentevent.IngestInput{Payload: payload, Machine: machine})
	if err != nil {
		return err
	}
	c.Set(hubtime.Header, hubtime.Now()) // after the event: the runner knows that it was before
	return c.Status(http.StatusAccepted).JSON(StoredResponse{Stored: !res.Dropped, TaskKey: res.TaskKey})
}
