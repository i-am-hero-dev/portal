package handlers

import (
	"context"
	"encoding/json"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/errx"
)

// SessionIngest receives batches from authenticated runners.
type SessionIngest interface {
	Ingest(context.Context, *model.Runner, string, proto.SessionBatch) (proto.SessionAck, error)
}

// SetSessionEvents enables host log ingestion.
func (h *Handler) SetSessionEvents(s SessionIngest) { h.events = s }

func (h *Handler) postSessionEvents(c fiber.Ctx) error {
	if h.events == nil {
		return runner.ErrRunNotFound
	}
	noStore(c)
	body := c.BodyRaw()
	if len(body) > proto.MaxSessionBatchBytes {
		return fiber.ErrRequestEntityTooLarge
	}
	var b proto.SessionBatch
	if json.Unmarshal(body, &b) != nil {
		return errx.Validation("invalid session batch")
	}
	ack, err := h.events.Ingest(c.Context(), FromContext(c.Context()), c.Params("id"), b)
	if err != nil {
		return err
	}
	return c.JSON(ack)
}

// SetSessionCommands enables the durable messages to a session.
func (h *Handler) SetSessionCommands(s *service.SessionCommands) { h.commands = s }

// SessionCommands is the service behind them, for the MCP server.
func (h *Handler) SessionCommands() *service.SessionCommands { return h.commands }

func (h *Handler) exchangeCommands(c fiber.Ctx) error {
	noStore(c)
	if h.commands == nil {
		return runner.ErrRunNotFound
	}
	var q proto.CommandRequest
	if len(c.BodyRaw()) > 64<<10 || json.Unmarshal(c.BodyRaw(), &q) != nil {
		return errx.Validation("invalid session command")
	}
	reply, err := h.commands.Exchange(c.Context(), FromContext(c.Context()), c.Params("id"), &q)
	if err != nil {
		return err
	}
	return c.JSON(reply)
}
