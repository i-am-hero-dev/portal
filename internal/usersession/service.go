package usersession

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/audit"
	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// DefaultLifetime is how long a normal sign-in (Google, magic link, ...)
// stays valid at most. The Redis session also expires after a day without
// use (SESSION_MAX_AGE); this is the hard cap on top of that.
const DefaultLifetime = 30 * 24 * time.Hour

// Service creates, lists and revokes session records.
type Service struct {
	store Storage
	audit audit.Service
	log   *zap.Logger
	// now is replaceable in tests.
	now func() time.Time
	// changed is optional, see OnListChange.
	changed func(userID string)
}

// OnListChange sets what runs after a person signed in or out somewhere: the
// open Access page lists the browsers.
func (s *Service) OnListChange(f func(userID string)) { s.changed = f }

func (s *Service) noteChange(userID string) {
	if s.changed != nil {
		s.changed(userID)
	}
}

// New creates the service.
func New(store Storage, auditSvc audit.Service, log *zap.Logger) *Service {
	return &Service{store: store, audit: auditSvc, log: log, now: utc.Now}
}

// SetNow replaces the clock (tests only).
func (s *Service) SetNow(f func() time.Time) { s.now = f }

// Registration describes a session about to start.
type Registration struct {
	UserID   string
	Label    string
	IP       string
	Method   string
	Areas    []string
	Lifetime time.Duration
}

// Register writes the record of a new session and returns it.
func (s *Service) Register(ctx context.Context, r Registration) (*Session, error) {
	if r.UserID == "" {
		return nil, errx.Validation("session needs a user")
	}
	if r.Lifetime <= 0 {
		r.Lifetime = DefaultLifetime
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return nil, fmt.Errorf("session id: %w", err)
	}
	now := s.now()
	rec := &Session{
		ID: hex.EncodeToString(buf), TenantID: r.UserID, UserID: r.UserID,
		Label: r.Label, IP: r.IP, Method: r.Method, Areas: r.Areas,
		CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(r.Lifetime),
	}
	if err := s.store.Create(ctx, rec); err != nil {
		return nil, err
	}
	s.noteChange(r.UserID)
	return rec, nil
}

// Active returns the live record for id. A record past its expiry counts as
// gone even before the TTL index has removed it (that runs about once a minute).
func (s *Service) Active(ctx context.Context, id string) (*Session, error) {
	rec, err := s.store.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !rec.ExpiresAt.After(s.now()) {
		return nil, ErrNotFound
	}
	return rec, nil
}

// List returns the signed-in user's live sessions, newest first.
func (s *Service) List(ctx context.Context) ([]*Session, error) {
	return s.store.ListByTenant(ctx, s.now())
}

// Touch records activity (the guard calls it at most once per 5 minutes per session).
func (s *Service) Touch(ctx context.Context, id string) error {
	return s.store.Touch(ctx, id, s.now())
}

// Revoke deletes a session of the signed-in user: its record goes, so the
// guard signs that browser out on its next request. Audited.
func (s *Service) Revoke(ctx context.Context, userID, id string) error {
	rec, err := s.store.FindByID(ctx, id)
	if err != nil || rec.TenantID != userID {
		return errx.NotFound("session not found")
	}
	if err := s.store.Delete(ctx, id); err != nil {
		return errx.NotFound("session not found")
	}
	s.noteChange(userID)
	s.audit.Insert(ctx, &auditmodel.Audit{
		ObjectResource: "user_session", ObjectAction: auditmodel.ActionDelete, UserID: userID, ObjectID: id,
		From: map[string]any{"label": rec.Label, "method": rec.Method, "areas": rec.Areas, "event": "revoked"},
	})
	return nil
}

// End removes the record of a session that signed out on its own.
func (s *Service) End(ctx context.Context, userID, id string) {
	if err := s.store.Delete(ctxWithTenant(ctx, userID), id); err != nil && !errors.Is(err, ErrNotFound) {
		logctx.L(ctx, s.log).Debug("end session: delete record failed", zap.String("id", id), zap.Error(err))
	}
	s.noteChange(userID)
}
