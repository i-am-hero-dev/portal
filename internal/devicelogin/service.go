package devicelogin

import (
	"context"
	"errors"
	"time"

	"iamhero.dev/internal/audit"
	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/useragent"
	"iamhero.dev/pkg/utc"
)

// Limits on guessing and flooding. Counted per client address, and for code
// entry also per typed code (a code is ~40 bits and lives two minutes, so
// five tries make guessing hopeless).
const (
	startLimit  = 30 // new requests per address per startWindow
	startWindow = 10 * time.Minute
	lookupLimit = 120 // QR-link opens per address per lookupWindow
	lookupWin   = time.Minute
	codeLimit   = 5 // typed codes per address and per code per codeWindow
	codeWindow  = 10 * time.Minute
)

// Service runs the device sign-in flow.
type Service struct {
	store   *Store
	limiter *Limiter
	audit   audit.Service
	now     func() time.Time
}

// New creates the service.
func New(store *Store, limiter *Limiter, auditSvc audit.Service) *Service {
	return &Service{store: store, limiter: limiter, audit: auditSvc, now: utc.Now}
}

// Start creates a request for a new browser and returns the device code for
// its cookie. The request is what the QR code and user code point at.
func (s *Service) Start(ctx context.Context, userAgent, ip string) (string, *Request, error) {
	if err := s.allow(ctx, "start:"+ip, startLimit, startWindow); err != nil {
		return "", nil, err
	}
	deviceCode, err := NewDeviceCode()
	if err != nil {
		return "", nil, err
	}
	lookup, err := NewLookupID()
	if err != nil {
		return "", nil, err
	}
	now := s.now()
	req := &Request{
		LookupID: lookup, DeviceHash: hashCode(deviceCode), UserAgent: truncate(userAgent, 300), IP: ip,
		CreatedAt: now, ExpiresAt: now.Add(RequestTTL), Status: StatusPending,
	}
	// A taken user code is astronomically unlikely; a few redraws cover it.
	for range 5 {
		if req.UserCode, err = NewUserCode(); err != nil {
			return "", nil, err
		}
		ok, err := s.store.Create(ctx, req, RequestTTL)
		if err != nil {
			return "", nil, err
		}
		if ok {
			s.record(ctx, "", req.LookupID, auditmodel.ActionInsert, map[string]any{"event": "requested", "ip": ip, "device": useragent.Label(userAgent)})
			return deviceCode, req, nil
		}
	}
	return "", nil, errx.Internal("could not allocate a sign-in code")
}

// Pending returns the open request behind a QR link, for the approval page.
// A decided or expired request is ErrNotFound.
func (s *Service) Pending(ctx context.Context, ip, lookupID string) (*Request, error) {
	if err := s.allow(ctx, "lookup:"+ip, lookupLimit, lookupWin); err != nil {
		return nil, err
	}
	if !ValidLookupID(lookupID) {
		return nil, ErrNotFound
	}
	r, err := s.store.Get(ctx, lookupID)
	if err != nil {
		return nil, err
	}
	if r.Status != StatusPending {
		return nil, ErrNotFound
	}
	return r, nil
}

// FindByCode resolves a code typed on the signed-in device to its lookup id.
// Limited per typist (who: "user:<id>" or "ip:<addr>") and per code; a wrong code and an expired one look the same.
func (s *Service) FindByCode(ctx context.Context, who, typed string) (string, error) {
	if err := s.allow(ctx, "code-who:"+who, codeLimit, codeWindow); err != nil {
		return "", err
	}
	code, ok := NormalizeUserCode(typed)
	if !ok {
		return "", ErrNotFound
	}
	if err := s.allow(ctx, "code:"+code, codeLimit, codeWindow); err != nil {
		return "", err
	}
	return s.store.LookupByCode(ctx, code)
}

// FindByTypedCode is FindByCode for a caller that already counts the person's
// tries in a budget of its own (the Access page, which shares one lookup
// between three flows): only the per-code limit is applied here, so a typo
// or a computer's code does not use up the person's browser-code tries.
func (s *Service) FindByTypedCode(ctx context.Context, typed string) (string, error) {
	code, ok := NormalizeUserCode(typed)
	if !ok {
		return "", ErrNotFound
	}
	if err := s.allow(ctx, "code:"+code, codeLimit, codeWindow); err != nil {
		return "", err
	}
	return s.store.LookupByCode(ctx, code)
}

func (s *Service) allow(ctx context.Context, key string, limit int64, window time.Duration) error {
	ok, err := s.limiter.Allow(ctx, key, limit, window)
	if err != nil {
		return err
	}
	if !ok {
		return ErrRateLimited
	}
	return nil
}

// Approve lets the browser behind lookupID sign in as the approver.
func (s *Service) Approve(ctx context.Context, lookupID string, g *Grant) (*Request, error) {
	if !ValidLookupID(lookupID) {
		return nil, ErrNotFound
	}
	areas, life, err := g.resolve(s.now())
	if err != nil {
		return nil, err
	}
	r, err := s.store.Decide(ctx, lookupID, func(r *Request) {
		r.Status, r.UserID, r.Areas, r.LifetimeSec = StatusApproved, g.ApproverID, areas, int64(life.Seconds())
	})
	if err != nil {
		return nil, err
	}
	s.record(ctx, g.ApproverID, lookupID, auditmodel.ActionUpdate, map[string]any{
		"event": "approved", "ip": r.IP, "device": useragent.Label(r.UserAgent), "areas": areas, "days": g.Days,
	})
	return r, nil
}

// Deny refuses the request; the new browser is told on its next poll.
func (s *Service) Deny(ctx context.Context, lookupID, userID string) (*Request, error) {
	if !ValidLookupID(lookupID) {
		return nil, ErrNotFound
	}
	r, err := s.store.Decide(ctx, lookupID, func(r *Request) { r.Status = StatusDenied })
	if err != nil {
		return nil, err
	}
	s.record(ctx, userID, lookupID, auditmodel.ActionUpdate, map[string]any{"event": "denied", "ip": r.IP, "device": useragent.Label(r.UserAgent)})
	return r, nil
}

// Poll is called by the new browser with its cookie's device code. An
// approved result is single use: the request is gone after it.
func (s *Service) Poll(ctx context.Context, deviceCode string) (Outcome, *Request, error) {
	if deviceCode == "" {
		return OutcomeExpired, nil, nil
	}
	r, err := s.store.Take(ctx, hashCode(deviceCode))
	switch {
	case errors.Is(err, ErrNotFound):
		return OutcomeExpired, nil, nil
	case err != nil:
		return OutcomeExpired, nil, err
	}
	switch r.Status {
	case StatusApproved:
		return OutcomeApproved, r, nil
	case StatusDenied:
		return OutcomeDenied, r, nil
	}
	return OutcomePending, r, nil
}

// ForDevice returns the request of this browser's device code (wait page, QR).
func (s *Service) ForDevice(ctx context.Context, deviceCode string) (*Request, error) {
	if deviceCode == "" {
		return nil, ErrNotFound
	}
	id, err := s.store.LookupByDevice(ctx, hashCode(deviceCode))
	if err != nil {
		return nil, err
	}
	r, err := s.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.Status != StatusPending {
		return nil, ErrNotFound
	}
	return r, nil
}

// Cancel withdraws this browser's request.
func (s *Service) Cancel(ctx context.Context, deviceCode string) error {
	if deviceCode == "" {
		return nil
	}
	return s.store.Cancel(ctx, hashCode(deviceCode))
}

// record writes an audit entry (fire and forget, like the rest of the app).
func (s *Service) record(ctx context.Context, userID, lookupID string, action auditmodel.ActionType, detail map[string]any) {
	s.audit.Insert(ctx, &auditmodel.Audit{
		ObjectResource: "device_login", ObjectAction: action, UserID: userID, ObjectID: lookupID, To: detail,
	})
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
