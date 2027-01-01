// Package wal is the project state log (write-ahead log): one append-only
// feed of entries per project that a new session reads before it starts and
// a finished lane, push, deploy or decision adds to. It replaces a markdown
// file in git, which every session in a shared tree wrote to at once.
package wal

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/wal/model"
)

// Storage persists entries. Every method is tenant-scoped by ctx.
type Storage interface {
	// Insert stores an entry. An entry with an ImportKey that is already
	// stored is not stored again; inserted is false then.
	Insert(ctx context.Context, e *model.Entry) (inserted bool, err error)
	// ByKey loads the entry of a project that has this ImportKey. One that is
	// not there is an error of its own, never errx.NotFound: the caller knows
	// that it was stored.
	ByKey(ctx context.Context, project, importKey string) (*model.Entry, error)
	// Find returns the entries matching the filter, newest first.
	Find(ctx context.Context, f *Filter) ([]model.Entry, error)
	// Get loads one entry of a project (errx.NotFound when missing).
	Get(ctx context.Context, project string, id bson.ObjectID) (*model.Entry, error)
}

// Filter selects entries of one project.
type Filter struct {
	ProjectKey string
	// TaskKey keeps entries that name this task.
	TaskKey string
	Kind    model.Kind
	// Query is a case-insensitive substring of the title or the body.
	Query string
	// Session keeps entries written by this session id.
	Session string
	// Since keeps entries written after this time.
	Since time.Time
	// BeforeID and BeforeAt name an entry: only entries older than it come
	// back (paging).
	BeforeID bson.ObjectID
	BeforeAt time.Time
	// Limit is how many entries at most; the service sets it.
	Limit int
}

// ProjectChecker says whether a project is visible to the caller. It
// returns errx.NotFound otherwise, and nothing is then read or written.
type ProjectChecker interface {
	Check(ctx context.Context, key string) error
}

// AppendInput is an entry to write.
type AppendInput struct {
	ProjectKey string
	Title      string
	Kind       string
	Body       string
	TaskKeys   []string
	Commits    []string
	Session    string
	// Author is the display name of the writer.
	Author string
	// Key makes a repeated append harmless: when the project has an entry with
	// it, that entry is returned as it is, whatever this one says. Empty = the
	// entry is always added. For iamhero's own writers; no tool takes one.
	Key string
}

// ReadInput selects entries to read; empty fields mean no filter.
type ReadInput struct {
	ProjectKey string
	TaskKey    string
	Kind       string
	Query      string
	Session    string
	Since      time.Time
	// Before is the id of an entry: only older ones are returned.
	Before string
	// Limit defaults to DefaultLimit and is capped at MaxLimit.
	Limit int
}

// Read limits.
const (
	DefaultLimit = 10
	MaxLimit     = 100
)

// Service is the WAL.
type Service interface {
	// Append adds an entry to a project the caller can see.
	Append(ctx context.Context, in *AppendInput) (*model.Entry, error)
	// Read returns entries of a project the caller can see, newest first.
	Read(ctx context.Context, in *ReadInput) ([]model.Entry, error)
}
