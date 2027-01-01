// Package secscan reads the new commits of a project at the interval its owner set
// and checks the added lines, and files that a new name brings under a rule, with fixed rules. A
// model that did not write them reads them too when the owner turned that on.
package secscan

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/errx"
)

var (
	// ErrChanged: somebody else saved the setting since the page was read.
	ErrChanged = errx.Conflict("The setting was changed meanwhile. Reload the page and try again.")
	// ErrMoved: the checkpoint is not where the caller read it.
	ErrMoved = errx.Conflict("The scan or its settings changed. Reload the page.")
	// ErrNoAccess: the GitHub App cannot read the repo.
	ErrNoAccess = errors.New("no access to the repo")
	// ErrUnreadable: GitHub will never give this in a form that can be read.
	ErrUnreadable = errors.New("cannot be read")
	// ErrKey: the stored key of the path ids does not open with a known encryption key.
	ErrKey = errors.New("the key of the path ids does not open")
)

// Store keeps the scans and their findings.
type Store interface {
	// Get returns the scan of a project; one that was never set is off.
	Get(ctx context.Context, projectID bson.ObjectID) (*model.Scan, error)
	// SetInterval stores the interval, and whether a model reads too, while the setting
	// still has this version, else ErrChanged.
	SetInterval(ctx context.Context, projectID bson.ObjectID, version, days int, models bool) error
	// On lists the scans of all tenants that are on.
	On(ctx context.Context) ([]model.Scan, error)
	// SetIDKey replaces the sealed key of the ids of paths while it is old, "" = none yet;
	// else ErrMoved.
	SetIDKey(ctx context.Context, projectID bson.ObjectID, old, sealed string) error
	// WithIDKey lists the scans of all tenants that have such a key, also those that are off.
	WithIDKey(ctx context.Context) ([]model.Scan, error)
	// Move sets the checkpoint of repo from one commit to another, while the project is
	// scanned and was turned off offs times. One that is there already is no error; one
	// that is elsewhere, or a scan that was turned off, is ErrMoved.
	Move(ctx context.Context, projectID bson.ObjectID, offs int, repo, from, to string) error
	// Pass moves the checkpoint over the commits of a problem of the last scan and
	// marks the problem, while the project is scanned; ErrMoved when it is not, or when
	// there is no such problem any more.
	Pass(ctx context.Context, projectID bson.ObjectID, repo, from, to string) error
	// Finish stores how a scan ended, while the project is scanned, was not turned
	// off since it began, and no scan that started later has ended. It returns the
	// result that is stored of this scan, nil when it was refused. stored is false when
	// an earlier try stored it: that one stays as it is, also when the scan is off by now.
	Finish(ctx context.Context, projectID bson.ObjectID, r *model.Result) (accepted *model.Result, stored bool, err error)

	// AddFindings stores those that are not stored yet.
	AddFindings(ctx context.Context, found []model.Finding) error
	// Findings returns the newest and how many there are.
	Findings(ctx context.Context, projectID bson.ObjectID, limit int) ([]model.Finding, int, error)
}

// GitHub opens a repo of a project; ErrNoAccess when the App may not read it.
type GitHub interface {
	OpenScan(ctx context.Context, tenantID string, projectID bson.ObjectID, repo string) (Repo, error)
}

// Repo reads one repo.
type Repo interface {
	// Head is the newest commit of the default branch.
	Head(ctx context.Context) (string, error)
	// Between lists the commits that head has and base has not, the oldest first,
	// also when base is no ancestor of head. known is false when the repo has no
	// base any more. With more than limit it returns only their number.
	Between(ctx context.Context, base, head string, limit int) (shas []string, total int, known bool, err error)
	// Commit is what a commit changed against its first parent; ErrUnreadable for one
	// that is too large.
	Commit(ctx context.Context, sha string) (*Commit, error)
	// Against is what a merge changed against another of its parents.
	Against(ctx context.Context, parent, sha string) (*Commit, error)
	// Text is the whole content of a file by File.Blob; ErrUnreadable when it is too large
	// or no file.
	Text(ctx context.Context, blob string) (string, error)
	// Stands says whether the default branch still is or is built on this commit.
	Stands(ctx context.Context, sha string) (bool, error)
}

// Commit is what a commit changed.
type Commit struct {
	Parents []string // a merge has more than one
	Files   []File
	// All is false when the commit may have more files than these.
	All bool
}

// File is a changed file.
type File struct {
	Path string
	// Was is the name before, of a file that was renamed.
	Was string
	// Blob is git's id of the content after the change.
	Blob string
	// Patch is the unified diff; empty when there is none, as for a binary file.
	Patch string
	// Added and Removed are the numbers of changed lines.
	Added, Removed int
}

// Reports is the state log (WAL) of the projects.
type Reports interface {
	// Add adds an entry. One with a key that the project has already is not added again.
	// A project that is gone is errx.NotFound.
	Add(ctx context.Context, projectID bson.ObjectID, r *Report) error
}

// Report is what the state log says about a scan.
type Report struct{ Key, Title, Body string }

// Input names the project of a scan.
type Input struct {
	TenantID  string `json:"tenantID"`
	ProjectID string `json:"projectID"`
}

// Plan is what a scan reads.
type Plan struct {
	Over  bool      `json:"over,omitempty"` // off, or the project is gone
	At    time.Time `json:"at"`
	Offs  int       `json:"offs,omitempty"`
	Repos []string  `json:"repos,omitempty"`
	// Models: a model reads too; ReadOffs is the count of Offs for that.
	Models   bool `json:"models,omitempty"`
	ReadOffs int  `json:"readOffs,omitempty"`
}

// Range is the commits of one repo that a scan reads. The workflow keeps it, so a
// repeated step reads the same ones.
type Range struct {
	Repo string   `json:"repo"`
	From string   `json:"from,omitempty"` // empty = never read
	Head string   `json:"head,omitempty"`
	SHAs []string `json:"shas,omitempty"`
	// Problem is why they cannot be read; Lasting when the next scan would say the same
	// and the branch is still built on Head, so a person may go on from there.
	Problem string `json:"problem,omitempty"`
	Lasting bool   `json:"lasting,omitempty"`
	Offs    int    `json:"offs,omitempty"` // of the plan, for the move
	// ReadOffs is of the plan too, for a range that a model reads.
	ReadOffs int `json:"readOffs,omitempty"`
}

// Batch is some commits of a range.
type Batch struct {
	Repo string   `json:"repo"`
	SHAs []string `json:"shas"`
}

// BatchResult says how the reading of a batch ended.
type BatchResult struct {
	Skipped int    `json:"skipped,omitempty"` // commits that GitHub did not give
	Found   int    `json:"found"`
	Problem string `json:"problem,omitempty"`
}
