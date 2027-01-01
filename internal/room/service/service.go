// Package service implements the room log: validation and the "room exists
// for the caller" rule on top of the storage.
package service

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	"iamhero.dev/internal/room"
	"iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var _ room.Service = (*Service)(nil)

// maxAuthorLen bounds the display label, which comes from a session name.
const maxAuthorLen = 200

// Config holds the dependencies of Service.
type Config struct {
	Storage  room.Storage
	Resolver room.Resolver
	// Activity, Sessions and Notifier make room membership and notifications
	// work; without them a room has no members and tells nobody.
	Activity room.Activity
	Sessions room.Sessions
	Notifier room.Notifier
	// Publisher announces a stored line to the live stream, so an open room
	// panel shows it at once; nil means no announcement (the panel then
	// catches up on its next refresh).
	Publisher event.Publisher
	// Logger is for notification failures; nil means no logging.
	Logger *zap.Logger
	// Clock is the time source; nil means utc.Now.
	Clock func() time.Time
}

// Validate checks that every dependency is set.
func (c *Config) Validate() error {
	if c.Storage == nil || c.Resolver == nil {
		return errors.New("room: storage and resolver are required")
	}
	return nil
}

// Service is the room log.
type Service struct {
	cfg Config
}

// New creates the service.
func New(cfg Config) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.Logger == nil {
		cfg.Logger = zap.NewNop()
	}
	if cfg.Clock == nil {
		cfg.Clock = utc.Now
	}
	return &Service{cfg: cfg}, nil
}

// Post validates everything first (name, kind, text, author), then checks
// that the room exists for the caller, and only then writes. A caller can
// not post a system line.
func (s *Service) Post(ctx context.Context, in *room.PostInput) (*model.Line, error) {
	ref, err := model.ParseRoom(in.Room)
	if err != nil {
		return nil, err
	}
	kind, err := model.ParseKind(in.Kind)
	if err != nil {
		return nil, err
	}
	text, err := model.CleanText(in.Text)
	if err != nil {
		return nil, err
	}
	author := strings.TrimSpace(in.Author)
	if author == "" || utf8.RuneCountInString(author) > maxAuthorLen {
		return nil, errx.Validation("author is required")
	}
	if err := s.cfg.Resolver.Resolve(ctx, ref); err != nil {
		return nil, err
	}
	l := &model.Line{
		ID: bson.NewObjectID(), TenantID: tenant.Get(ctx), Room: ref.Name, ProjectKey: ref.ProjectKey,
		Kind: kind, Text: text, Author: author, AuthorSession: in.AuthorSession, Machine: in.Machine,
		OwnerID:   actor.OwnerOr(ctx, tenant.Get(ctx)),
		CreatedAt: s.cfg.Clock(),
	}
	if err := s.cfg.Storage.Insert(ctx, l); err != nil {
		return nil, err
	}
	s.announce(ctx, l)
	s.notifyPost(ctx, l, ref)
	return l, nil
}

// Read returns the lines after in.Since (oldest first), or the newest
// lines when Since is empty. An unknown or invisible room is NotFound. Lines
// of other members come without their session and machine.
func (s *Service) Read(ctx context.Context, in *room.ReadInput) ([]model.Line, error) {
	lines, err := s.linesFor(ctx, in)
	me := actor.OwnerOr(ctx, tenant.Get(ctx))
	for i := range lines {
		lines[i].HideFrom(me)
	}
	return lines, err
}

// linesFor picks the lines Read returns, as they are stored.
func (s *Service) linesFor(ctx context.Context, in *room.ReadInput) ([]model.Line, error) {
	ref, err := model.ParseRoom(in.Room)
	if err != nil {
		return nil, err
	}
	limit := in.Limit
	switch {
	case limit < 0:
		return nil, errx.Validation("limit must be positive")
	case limit == 0:
		limit = room.DefaultLimit
	case limit > room.MaxLimit:
		limit = room.MaxLimit
	}
	since := strings.TrimSpace(in.Since)
	var sinceID bson.ObjectID
	if since != "" {
		if sinceID, err = bson.ObjectIDFromHex(since); err != nil {
			return nil, errx.Validation("since must be the id of a line")
		}
	}
	if err = s.cfg.Resolver.Resolve(ctx, ref); err != nil {
		return nil, err
	}
	if since == "" {
		return s.readUnread(ctx, ref.Name, in.Session, limit)
	}
	after, err := s.cfg.Storage.Find(ctx, ref.Name, sinceID)
	if err != nil {
		return nil, errx.Validation("since: no such line in this room")
	}
	return s.cfg.Storage.After(ctx, ref.Name, after, limit)
}
