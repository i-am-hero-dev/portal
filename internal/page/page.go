// Package page stores and serves task pages: self-contained HTML files an
// agent builds for a decision (a gallery of frames, a list of lines with
// answer fields) and uploads to a task.
//
// The file is written by an agent, so it is untrusted code. Two rules follow
// and the rest of the package exists to keep them:
//
//   - The HTML is only ever served from the separate pages host (see host.go),
//     under a Content-Security-Policy that sandboxes it (headers.go). The hub
//     host never serves these bytes and never renders them through templ.Raw.
//   - The hub validates only the shape of an upload (size, UTF-8, extension);
//     it does not try to sanitise HTML. The browser sandbox is the defence.
package page

import (
	"crypto/rand"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// Limits. A page carries its images as base64, so it is larger than an
// attachment (5 MB). 15 MB stays under MongoDB's 16 MB document limit, which
// matters when R2 is not configured and the bytes are kept in MongoDB.
const (
	MaxSize    = 15 << 20
	MaxPerTask = 20
	// MaxTitle is the longest accepted page title, in characters.
	MaxTitle = 120
)

// Page kinds. A question page is tied to a task and served under /q/<slug>;
// a public page belongs to the account only, carries no task and is served
// under /p/<slug> without any banner, to be shared with people outside it.
const (
	KindQuestions = "q"
	KindPublic    = "p"
)

// MaxPublic is how many public pages an account may keep (a per-account
// storage quota follows separately).
const MaxPublic = 50

// Errors. Messages are written for the agent that gets them from curl.
var (
	ErrNotFound = errx.NotFound("page not found")
	ErrTooBig   = errx.Validation("a page must be 15 MB or smaller")
	ErrEmpty    = errx.Validation("the page is empty")
	ErrType     = errx.Validation("a page is one self-contained .html or .htm file in UTF-8 text")
	ErrTooMany  = errx.Validation("a task can hold at most 20 pages; delete one first")
	ErrTooManyP = errx.Validation("an account can hold at most 50 public pages; unpublish one first")
	ErrLink     = errx.NotFound("upload link is invalid, used or expired; ask for a new one")
)

// Page is the metadata of one published page. The bytes live in the blob
// store under StorageKey; listing never loads them.
type Page struct {
	ID       bson.ObjectID `bson:"_id"`
	TenantID string        `bson:"tenantID"`
	TaskID   bson.ObjectID `bson:"taskID"`
	// TaskKey is the task's key at the time of the upload, for the Pages panel
	// and answers; empty on a public page (TaskID is zero there too).
	TaskKey string `bson:"taskKey"`
	Kind    string `bson:"kind"`
	// Slug is the unguessable id in the public URL. Knowing it is the read
	// credential for the HTML, like an unlisted document.
	Slug  string `bson:"slug"`
	Title string `bson:"title"`
	// Version starts at 1 and goes up by one each time an upload replaces
	// the content in place; answers are kept per version (replace.go).
	Version    int         `bson:"version"`
	Size       int         `bson:"size"`
	SHA256     string      `bson:"sha256"`
	StorageKey string      `bson:"storageKey"`
	CreatedBy  actor.Actor `bson:"createdBy"`
	CreatedAt  time.Time   `bson:"createdAt"`
	// UpdatedAt and UpdatedBy are set when an upload replaced the content in
	// place (replace.go); nil on a page that was never replaced.
	UpdatedAt *time.Time   `bson:"updatedAt,omitempty"`
	UpdatedBy *actor.Actor `bson:"updatedBy,omitempty"`
	// DisabledAt is set when the owner switched the page off (takedown.go): the
	// pages host answers 404 for it while the record and bytes stay, so the
	// switch can be undone. DisabledScope says whether the page was switched
	// off alone ("page") or with its whole account ("account").
	DisabledAt     *time.Time `bson:"disabledAt,omitempty"`
	DisabledScope  string     `bson:"disabledScope,omitempty"`
	DisabledReason string     `bson:"disabledReason,omitempty"`
	// SealedAt is set while a replace carries the answers to the next
	// version (answer_guard.go): a save that sees it is not acknowledged.
	SealedAt  *time.Time    `bson:"sealedAt,omitempty"`
	SealToken bson.ObjectID `bson:"sealToken,omitempty"` // the replace holding the seal
	// VersionSeq is the highest version number a replace was given; the
	// published Version can be lower when a replace failed (numbers skip).
	VersionSeq int `bson:"versionSeq,omitempty"`
	// Versions are the replaced versions that stay readable, oldest first
	// (versions.go); the newest is the record itself.
	Versions []Version `bson:"versions,omitempty"`
	// Old marks a copy made by At or pinned: one version, only for reading.
	// Newest is then the number of the current one.
	Old    bool `bson:"-"`
	Newest int  `bson:"-"`
}

// base62 is the slug alphabet.
const base62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// slugLen is 22 base62 characters: about 131 bits, more than the 128 the
// design asks for.
const slugLen = 22

// newSlug returns a random unguessable slug. Bytes of 248 and above are
// skipped so that b%62 is uniform (248 = 4*62).
func newSlug() string {
	out := make([]byte, 0, slugLen)
	buf := make([]byte, 32)
	for len(out) < slugLen {
		// crypto/rand.Read never returns an error (Go 1.24+: it crashes the
		// program instead), so there is nothing to handle here.
		_, _ = rand.Read(buf) //nolint:errcheck // documented to never fail
		for _, b := range buf {
			if b < 248 && len(out) < slugLen {
				out = append(out, base62[int(b)%62])
			}
		}
	}
	return string(out)
}

// validSlug reports whether s has the shape newSlug produces. The host router
// checks it before any database lookup, so junk paths cost nothing.
func validSlug(s string) bool {
	if len(s) != slugLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') {
			return false
		}
	}
	return true
}

// Field names used in raw MongoDB filters in several files of this package.
const (
	fieldExpiresAt     = "expiresAt"
	fieldDisabledScope = "disabledScope"
	fieldPageID        = "pageID"
	fieldVersion       = "version"
	fieldSealedAt      = "sealedAt"
	fieldSealToken     = "sealToken"
	fieldVersionSeq    = "versionSeq"
	fieldWrite         = "write"
	fieldSlot          = "slot"
)
