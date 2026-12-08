package devicelogin

import (
	"errors"
	"time"
)

// Status of a sign-in request.
type Status string

// Request states: pending until a signed-in device decides.
const (
	StatusPending  Status = "pending"
	StatusApproved Status = "approved"
	StatusDenied   Status = "denied"
)

// RequestTTL is how long a request lives; after that the new browser has to
// start again. Short on purpose: the code is on a screen for anyone to see.
const RequestTTL = 2 * time.Minute

// Errors the handlers turn into messages.
var (
	// ErrNotFound: no such request (never existed, expired, or already decided).
	ErrNotFound = errors.New("sign-in request not found")
	// ErrRateLimited: too many tries from this address or for this code.
	ErrRateLimited = errors.New("too many attempts")
)

// Request is one pending (or just decided) sign-in of a new browser. It is
// stored in Redis as JSON for RequestTTL.
type Request struct {
	LookupID string `json:"lookupID"`
	// UserCode is the short code both screens show for comparison.
	UserCode string `json:"userCode"`
	// DeviceHash is sha256 of the device code in the new browser's cookie.
	DeviceHash string `json:"deviceHash"`
	// UserAgent and IP are what the server saw on the new browser's request.
	// UserAgent is untrusted text; only its pkg/useragent label is shown big.
	UserAgent string    `json:"userAgent"`
	IP        string    `json:"ip"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	Status    Status    `json:"status"`
	// Set when approved:
	UserID string   `json:"userID,omitempty"`
	Areas  []string `json:"areas,omitempty"`
	// LifetimeSec is the session length that was granted.
	LifetimeSec int64 `json:"lifetimeSec,omitempty"`
}

// Outcome is what the new browser learns when it polls.
type Outcome int

// Poll results.
const (
	// OutcomePending: nobody decided yet; keep polling.
	OutcomePending Outcome = iota
	// OutcomeApproved: collect the session now (single use).
	OutcomeApproved
	// OutcomeDenied: the person said no.
	OutcomeDenied
	// OutcomeExpired: too late, unknown cookie, or already collected.
	OutcomeExpired
)

// lifetime is the session length that was granted with the approval.
func lifetime(r *Request) time.Duration { return time.Duration(r.LifetimeSec) * time.Second }
