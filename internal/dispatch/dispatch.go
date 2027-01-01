// Package dispatch is the "tell my sessions" assistant: the owner writes one
// instruction in plain words ("tell whoever works on HERO-2 to run the
// tests"), and Claude Haiku, called through the Anthropic Messages API with
// two tools (list_sessions, send_session_message), picks the session(s) and
// queues the message(s) in the agent inbox. The model never reaches a session
// directly: it can only do what the two tools do, in the owner's tenant.
package dispatch

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	anthropicsdk "github.com/anthropics/anthropic-sdk-go"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/errx"
)

// DefaultModel is cheap and fast: routing a sentence needs no big model.
const DefaultModel anthropicsdk.Model = "claude-haiku-5-5"

// Limits that bound one dispatch (cost and blast radius).
const (
	// maxTurns caps model round trips: list, send, answer fit in three.
	maxTurns = 6
	// maxSends caps messages one instruction may queue.
	maxSends = 5
	// maxInstruction caps the owner's text.
	maxInstruction = 2000
	// SenderName is how the receiving session sees the sender.
	SenderName = "the owner (via dispatcher)"
)

// Messages is the part of the Anthropic client the dispatcher uses; tests
// replace it with a script.
type Messages interface {
	New(ctx context.Context, params *anthropicsdk.MessageNewParams) (*anthropicsdk.Message, error)
}

// Sender queues a direct message for a session (the agent inbox).
type Sender interface {
	SendToSession(ctx context.Context, sessionID, text, by string) (*agentmsg.Message, error)
}

// Config holds the dependencies of Service.
type Config struct {
	Messages Messages
	Sessions agentevent.SessionList
	Sender   Sender
	Logger   *zap.Logger
	// Model overrides DefaultModel.
	Model anthropicsdk.Model
}

// Validate checks that every dependency is set.
func (c *Config) Validate() error {
	switch {
	case c.Messages == nil:
		return errors.New("dispatch: messages client is required")
	case c.Sessions == nil:
		return errors.New("dispatch: session list is required")
	case c.Sender == nil:
		return errors.New("dispatch: sender is required")
	case c.Logger == nil:
		return errors.New("dispatch: logger is required")
	}
	return nil
}

// Service runs dispatches.
type Service struct{ cfg Config }

// New validates cfg and creates the service.
func New(cfg Config) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.Model == "" {
		cfg.Model = DefaultModel
	}
	return &Service{cfg: cfg}, nil
}

// Sent is one message the dispatcher queued.
type Sent struct {
	SessionID string
	Machine   string
	TaskKey   string
	Text      string
}

// Result is what the owner sees after a dispatch.
type Result struct {
	// Reply is the model's one-paragraph answer ("Sent to … on build-box").
	Reply string
	Sent  []Sent
}

// Dispatch runs one instruction through the model and its tools. With a
// project, the model sees and reaches only the sessions that work in it.
func (s *Service) Dispatch(ctx context.Context, instruction string, project bson.ObjectID) (*Result, error) {
	instruction = strings.TrimSpace(instruction)
	if instruction == "" {
		return nil, errx.Validation("Type an instruction first")
	}
	if utf8.RuneCountInString(instruction) > maxInstruction {
		return nil, errx.Validation("instruction is longer than 2000 characters")
	}
	run := &run{svc: s, res: &Result{}, project: project}
	return run.loop(ctx, instruction)
}
