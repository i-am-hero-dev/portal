// Package model holds the data of agent runners: the owner's machines that
// run iamhero tasks with an agent (HERO-152).
package model

import (
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// OnlineWindow is how long after its last call a runner still counts as
// online. The runner says hello every 30s, so two missed calls = offline.
const OnlineWindow = 90 * time.Second

// Runner is one paired machine. It is created when the owner approves a
// pairing code and lives until it is revoked (revoked runners stay listed
// so the owner can see what was cut off and when).
type Runner struct {
	ID       bson.ObjectID `bson:"_id,omitempty" json:"id"`
	TenantID string        `bson:"tenantID"      json:"-"`
	// Name is the machine's short name (from its hostname); Host is the
	// full hostname it reported. Both are runner-supplied text: shown only
	// through templ (escaped).
	Name string `bson:"name" json:"name"`
	Host string `bson:"host" json:"host"`
	// TokenHash is hex(sha256(plain runner token)); TokenPrefix is the first
	// characters, shown so two runners can be told apart without the secret.
	TokenHash   string `bson:"tokenHash"   json:"-"`
	TokenPrefix string `bson:"tokenPrefix" json:"tokenPrefix"`
	// Status is what the runner reported on its last hello.
	Status     Status     `bson:"status"               json:"status"`
	CreatedAt  time.Time  `bson:"createdAt"            json:"createdAt"`
	LastSeenAt *time.Time `bson:"lastSeenAt,omitempty" json:"lastSeenAt,omitempty"`
	RevokedAt  *time.Time `bson:"revokedAt,omitempty"  json:"revokedAt,omitempty"`
	// Remove are the owner's removal requests not yet handed to the runner.
	Remove []RemoveRequest `bson:"remove,omitempty" json:"-"`
	// RemoveAt is when the owner last asked for a removal: the page polls
	// for the answer for a minute after it (HERO-178 review).
	RemoveAt *time.Time `bson:"removeAt,omitempty" json:"-"`
}

// Online reports whether the runner called the hub within OnlineWindow.
func (r *Runner) Online(now time.Time) bool {
	return r.RevokedAt == nil && r.LastSeenAt != nil && now.Sub(*r.LastSeenAt) < OnlineWindow
}

// ProtocolVersion is the version of the runner-hub contract (paths, bodies,
// rules) this build speaks. Bump it when a change needs both sides updated;
// a runner that reports a lower one (or none: 0, an older runner) gets a
// warning on its doctor lines, and never an error: old runners keep working
// (HERO-222).
const ProtocolVersion = 1

// Status is the runner's own view of itself, sent with every hello.
type Status struct {
	Version string `bson:"version" json:"version"`
	// Protocol is the ProtocolVersion the runner was built with; 0 = a
	// runner from before it existed.
	Protocol int `bson:"protocol,omitempty" json:"protocol,omitempty"`
	// MaxRuns is how many runs it takes at once; MinFreeGB is the free disk
	// it keeps (it refuses work below it); FreeGB is what it has now.
	MaxRuns   int     `bson:"maxRuns"   json:"maxRuns"`
	MinFreeGB int     `bson:"minFreeGB" json:"minFreeGB"`
	FreeGB    float64 `bson:"freeGB"    json:"freeGB"`
	// PublicKey is the runner's X25519 public key, base64 (HERO-166): run
	// secrets are sealed for it. The private half never leaves the machine.
	PublicKey string `bson:"publicKey,omitempty" json:"publicKey,omitempty"`
	// Doctor is the result of `iamhero runner doctor` on that machine.
	Doctor []Check `bson:"doctor" json:"doctor"`
	// Folders are its run folders; Removals the results of the owner's
	// last removal requests, newest last (HERO-178).
	Folders  []FolderStatus `bson:"folders,omitempty"  json:"folders,omitempty"`
	// Modes are the run modes this machine can do (HERO-199: a Linux box
	// has no Apple container, so no auto runs); empty = any (older runners).
	Modes []string `bson:"modes,omitempty" json:"modes,omitempty"`
	Removals []RemoveResult `bson:"removals,omitempty" json:"removals,omitempty"`
}

// Check levels of a doctor line.
const (
	CheckOK   = "ok"
	CheckWarn = "warn"
	CheckFail = "fail"
)

// Check is one doctor line: what was checked, the result, and the fix in
// one sentence when it is not ok.
type Check struct {
	Name   string `bson:"name"          json:"name"`
	Level  string `bson:"level"         json:"level"`
	Detail string `bson:"detail"        json:"detail"`
	Fix    string `bson:"fix,omitempty" json:"fix,omitempty"`
}

// Pairing states.
const (
	PairPending  = "pending"
	PairApproved = "approved"
	PairDenied   = "denied"
)

// Pairing is a machine asking to become a runner. It lives in Redis for
// PairingTTL. Only the machine knows Secret (Redis keeps its hash); the
// owner approves by the short Code, so seeing the code on a screen is not
// enough to collect the token.
type Pairing struct {
	Code       string    `json:"code"`
	SecretHash string    `json:"secretHash"`
	Name       string    `json:"name"`
	Host       string    `json:"host"`
	IP         string    `json:"ip"`
	CreatedAt  time.Time `json:"createdAt"`
	State      string    `json:"state"`
	// TenantID is set by the approval: the token is minted for this tenant
	// when the machine collects it.
	TenantID string `json:"tenantID,omitempty"`
}

// PairingTTL is how long a code waits for the owner.
const PairingTTL = 10 * time.Minute

// CanDo reports whether the machine can do runs in mode. A runner that
// reported no modes (older versions) is taken to do any (HERO-214).
func (r *Runner) CanDo(mode string) bool {
	if len(r.Status.Modes) == 0 {
		return true
	}
	return slices.Contains(r.Status.Modes, mode)
}
