// Package model holds the data of the project WAL: the state log that
// carries what happened in a project from one session to the next.
package model

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/taskkey"
)

// Kind says what an entry records.
type Kind string

const (
	// KindResult is something finished and checked, with its evidence.
	KindResult Kind = "RESULT"
	// KindDecision is a choice with its reason.
	KindDecision Kind = "DECISION"
	// KindLive is something that is now running on production.
	KindLive Kind = "LIVE"
	// KindNote is anything else worth the next session knowing.
	KindNote Kind = "NOTE"
)

// Kinds lists every kind, in the order the UI offers them.
var Kinds = []Kind{KindResult, KindDecision, KindLive, KindNote}

// Limits on what one entry may hold.
const (
	MaxTitle   = 200
	MaxBody    = 20000
	MaxKeys    = 50
	MaxCommits = 50
)

// Entry is one record of a project's WAL. Entries are append-only: a
// correction is a new entry, never an edit of an old one.
type Entry struct {
	ID         bson.ObjectID `bson:"_id"        json:"id"`
	TenantID   string        `bson:"tenantID"   json:"-"`
	ProjectKey string        `bson:"projectKey" json:"project_key"`
	Kind       Kind          `bson:"kind"       json:"kind"`
	Title      string        `bson:"title"      json:"title"`
	// Body is markdown written by an agent: untrusted, rendered through
	// pkg/markdown only.
	Body     string   `bson:"body"                json:"body"`
	TaskKeys []string `bson:"taskKeys,omitempty"  json:"task_keys,omitempty"`
	Commits  []string `bson:"commits,omitempty"   json:"commits,omitempty"`
	// Session is the session id the author gave; the Stop hook asks for
	// the entries of its own session.
	Session string `bson:"session,omitempty" json:"session,omitempty"`
	// Author is the token's display name.
	Author string `bson:"author,omitempty" json:"author,omitempty"`
	// CreatedAt is the server's time of the write; of an entry that was imported from
	// before the WAL was kept here, the time it was first written down.
	CreatedAt time.Time `bson:"createdAt" json:"created_at"`
	// ImportKey is set on entries that a writer may repeat, such as the report
	// of a security scan, and on imported ones. It is unique within the project.
	// Others have none.
	ImportKey string `bson:"importKey,omitempty" json:"-"`
}

// ParseKind checks a kind; empty means NOTE. Case does not matter.
func ParseKind(k string) (Kind, error) {
	k = strings.ToUpper(strings.TrimSpace(k))
	if k == "" {
		return KindNote, nil
	}
	for _, want := range Kinds {
		if Kind(k) == want {
			return want, nil
		}
	}
	return "", errx.Validation("kind must be RESULT, DECISION, LIVE or NOTE")
}

var (
	shaRe     = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	sessionRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

// CleanTitle trims the title and checks its length.
func CleanTitle(s string) (string, error) {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	if n == 0 || strings.ContainsAny(s, "\r\n") {
		return "", errx.Validation("title is required and must be one line")
	}
	if n > MaxTitle {
		return "", errx.Validation(fmt.Sprintf("title is longer than %d characters", MaxTitle))
	}
	return s, nil
}

// CleanBody trims the body and checks its length.
func CleanBody(s string) (string, error) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > MaxBody {
		return "", errx.Validation(fmt.Sprintf("body is longer than %d characters", MaxBody))
	}
	return s, nil
}

// CleanTaskKeys upper-cases and checks task keys and drops repeats.
func CleanTaskKeys(keys []string) ([]string, error) {
	if len(keys) > MaxKeys {
		return nil, errx.Validation(fmt.Sprintf("more than %d task keys", MaxKeys))
	}
	var out []string
	seen := map[string]bool{}
	for _, k := range keys {
		k = strings.ToUpper(strings.TrimSpace(k))
		if !taskkey.Valid(k) {
			return nil, errx.Validation("not a task key: " + k)
		}
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out, nil
}

// CleanCommits lower-cases and checks commit SHAs (7-40 hex) and drops repeats.
func CleanCommits(shas []string) ([]string, error) {
	if len(shas) > MaxCommits {
		return nil, errx.Validation(fmt.Sprintf("more than %d commits", MaxCommits))
	}
	var out []string
	seen := map[string]bool{}
	for _, s := range shas {
		s = strings.ToLower(strings.TrimSpace(s))
		if !shaRe.MatchString(s) {
			return nil, errx.Validation("not a commit sha (7-40 hex characters): " + s)
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, nil
}

// CleanSession checks a session id; empty is fine.
func CleanSession(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s != "" && !sessionRe.MatchString(s) {
		return "", errx.Validation("session_id has characters a session id never has")
	}
	return s, nil
}
