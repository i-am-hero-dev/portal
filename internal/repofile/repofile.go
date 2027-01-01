// Package repofile keeps a stored copy of the repo files that tasks link to
// (link kind "file": a repo, a commit and a path), so a chart or a document
// that lives in a private repo shows on the task page without a second upload.
//
// The waiter reads the files from GitHub (sync.go); a request reads only what
// is stored here. A file at a commit never changes, so a copy is read once and
// never refreshed. Task links are the source of truth: this package has nothing
// that cannot be read again from them.
package repofile

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/pkg/errx"
)

// MaxSize is the largest file that is copied: the limit of attachments.
const MaxSize = attachment.MaxSize

// Kind says how the task page shows a file.
type Kind string

// Kinds.
const (
	KindImage    Kind = "image"    // shown in place
	KindMarkdown Kind = "markdown" // rendered on demand
	KindOther    Kind = "other"    // only a link to GitHub
)

// ErrNotFound: the task has no such file, or it was not read yet.
var ErrNotFound = errx.NotFound("file not found")

// File is what is known of one linked file of one task. A link without a File
// was not read yet.
type File struct {
	ID       bson.ObjectID `bson:"_id,omitempty"`
	TenantID string        `bson:"tenantID"`
	TaskID   bson.ObjectID `bson:"taskID"`
	// Link is model.RepoFile.Key of the link.
	Link string `bson:"link"`
	Repo string `bson:"repo"`
	// SHA is the whole commit id, also when the link has a shortened one.
	SHA  string `bson:"sha,omitempty"`
	Path string `bson:"path"`
	// Problem is why there is no copy, for people to read; "" = there is one.
	Problem string `bson:"problem,omitempty"`
	// NotStarted marks a Problem that is no answer: one start of a sync failed. Another
	// edit of the task may have started one, so any sync reads the link.
	NotStarted  bool   `bson:"notStarted,omitempty"`
	Kind        Kind   `bson:"kind,omitempty"`
	ContentType string `bson:"contentType,omitempty"`
	Size        int    `bson:"size,omitempty"`
	// HTML is a rendered document. Only Find returns it, a list leaves it out.
	HTML string `bson:"html,omitempty"`
	// Shown is how many bytes of a document HTML has; 0 = all of them.
	Shown int `bson:"shown,omitempty"`
	// Width and Height are the size a picture is shown in; 0 = not known.
	Width  int       `bson:"width,omitempty"`
	Height int       `bson:"height,omitempty"`
	Blob   string    `bson:"blob,omitempty"` // git's id of the content
	ReadAt time.Time `bson:"readAt"`
}

// Ready reports whether there is a copy to show.
func (f *File) Ready() bool { return f != nil && f.Problem == "" }

// Refusal is an answer that will not change by asking again: the file is not
// there, or may not be read. Its text is shown on the task.
type Refusal struct{ Reason string }

func (r *Refusal) Error() string { return r.Reason }

// Refuse makes a Refusal.
func Refuse(reason string) error { return &Refusal{Reason: reason} }
