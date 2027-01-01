package tasktier

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

// ErrNotFound: nothing stored yet. Callers treat it as "this level is empty".
var ErrNotFound = errx.NotFound("no tier set stored")

// UserRow is the user's own set (their global tiers). One per tenant; the
// tenant is the user in this personal tracker. Created lazily from Builtin().
type UserRow struct {
	TenantID  string    `bson:"tenantID"`
	Tiers     Set       `bson:"tiers"`
	UpdatedAt time.Time `bson:"updatedAt"`
}

// ProjectRow is a project's own tier settings: its set (empty = the project
// has none and the user's set applies) and the "tier gates" switch, stored
// here so the project model stays untouched. One per tenant and project.
type ProjectRow struct {
	TenantID  string        `bson:"tenantID"`
	ProjectID bson.ObjectID `bson:"projectID"`
	Tiers     Set           `bson:"tiers,omitempty"`
	// Gates: tier gates for this project. Off by default; stored now, but the
	// UI shows no switch until the gates themselves are enforced.
	Gates     bool      `bson:"gates,omitempty"`
	UpdatedAt time.Time `bson:"updatedAt"`
}

// Read states of the repo file, see RepoRead.State.
const (
	ReadOK      = "ok"      // file found and valid
	ReadMissing = "missing" // no file on the default branch
	ReadInvalid = "invalid" // file found, Issues says what is wrong
	ReadError   = "error"   // GitHub could not be read (down, no access)
)

// ValidRead is the last time the file was read and valid.
type ValidRead struct {
	Repo    string    `bson:"repo"`
	SHA     string    `bson:"sha"`
	Tiers   Set       `bson:"tiers"`
	Version string    `bson:"version"`
	ReadAt  time.Time `bson:"readAt"`
}

// RepoRead is the cache of .iamhero/tier.yaml for one project: the newest
// read of the default repo's default branch, and the last valid one kept for
// when a later read fails.
type RepoRead struct {
	TenantID  string        `bson:"tenantID"`
	ProjectID bson.ObjectID `bson:"projectID"`
	// Repo is owner/name. A different default repo drops the whole row.
	Repo string `bson:"repo"`
	// HeadSHA is the default branch head the newest successful read saw; the
	// file is fetched again only when the head moves.
	HeadSHA string `bson:"headSHA,omitempty"`
	// CheckedAt is when GitHub was last asked (success or error).
	CheckedAt time.Time `bson:"checkedAt"`
	// AnsweredAt is when GitHub last answered; a failed read keeps it.
	AnsweredAt time.Time `bson:"answeredAt,omitempty"`
	// PushedSHA is the head of a push to the default branch, noted at PushedAt,
	// that no read has seen yet. It is cleared by the read that finds this head
	// and, because webhooks can come late or twice, by any answer a few minutes
	// after PushedAt. A failed or refused read keeps it.
	PushedSHA string    `bson:"pushedSHA,omitempty"`
	PushedAt  time.Time `bson:"pushedAt,omitempty"`
	State     string    `bson:"state"`
	// Issues explains ReadInvalid; Problem explains ReadError.
	Issues  []Issue `bson:"issues,omitempty"`
	Problem string  `bson:"problem,omitempty"`
	// LastValid survives invalid and error reads; a missing file clears it
	// (the file was deleted, so its old content is no longer the repo's rule).
	LastValid *ValidRead `bson:"lastValid,omitempty"`
}

// Behind: a push that this read does not cover is waiting to be read.
func (r *RepoRead) Behind() bool {
	return r != nil && r.PushedSHA != "" && r.PushedSHA != r.HeadSHA
}

// Sets stores the user's and the projects' sets. The tenant comes from ctx.
type Sets interface {
	// User returns the user's set; ErrNotFound before it was first read.
	User(ctx context.Context) (*UserRow, error)
	// CreateUserIfAbsent stores set as the user's only if there is none yet
	// and returns the row in force, so two first reads cannot disagree.
	CreateUserIfAbsent(ctx context.Context, set Set) (*UserRow, error)
	PutUser(ctx context.Context, set Set) error
	// Project returns the project's row; ErrNotFound when it has none.
	Project(ctx context.Context, projectID bson.ObjectID) (*ProjectRow, error)
	PutProjectSet(ctx context.Context, projectID bson.ObjectID, set Set) error
	// ClearProjectSet removes the project's set; its gates switch stays.
	ClearProjectSet(ctx context.Context, projectID bson.ObjectID) error
	SetGates(ctx context.Context, projectID bson.ObjectID, on bool) error
	// DeleteProject removes the project's whole row (set and switch).
	DeleteProject(ctx context.Context, projectID bson.ObjectID) error
	EnsureIndexes(ctx context.Context) error
}

// Reads stores the repo-file cache.
type Reads interface {
	// Get returns the project's cache row; ErrNotFound when there is none.
	Get(ctx context.Context, projectID bson.ObjectID) (*RepoRead, error)
	// Replace stores r in place of old, the row the read of r started from
	// (nil = there was none). It stores nothing and returns false when the row
	// changed since: another read finished, or a push arrived.
	Replace(ctx context.Context, old, r *RepoRead) (bool, error)
	Delete(ctx context.Context, projectID bson.ObjectID) error
	// MarkPushed notes on every cached read of repo (any tenant) that its
	// default branch moved to sha, as heard at the given time. It is the one deliberately cross-tenant
	// call, because a webhook names a repo, not a tenant.
	MarkPushed(ctx context.Context, repo, sha string, at time.Time) error
	EnsureIndexes(ctx context.Context) error
}

// FileRead is the answer of Files.ReadTierFile.
type FileRead struct {
	// HeadSHA is the default branch head the answer is about.
	HeadSHA string
	// Unchanged: HeadSHA equals the sha the caller already had, so no content
	// was fetched.
	Unchanged bool
	// Found is false when the default branch has no .iamhero/tier.yaml.
	Found   bool
	Content []byte
}

// Files reads .iamhero/tier.yaml from a repo's default branch, as the iamhero
// GitHub App. It never reads any other branch: that is what keeps a feature
// branch from changing the rules it is judged by.
type Files interface {
	// ReadTierFile reads the file at the head of repo's default branch.
	// knownSHA is the head the caller already read; when it is still the head
	// the file is not fetched again.
	ReadTierFile(ctx context.Context, tenantID, repo, knownSHA string) (FileRead, error)
}

// RepoUse is one project that takes its tiers from Repo.
type RepoUse struct {
	TenantID  string
	ProjectID bson.ObjectID
	Repo      string
}

// ProjectRepos says which repo a project has ("" = none): its default repo,
// else its only confirmed repo, the same rule runs use. The name is older
// than the rule.
type ProjectRepos interface {
	ProjectRepo(ctx context.Context, projectID bson.ObjectID) (string, error)
}

// TaskWriter writes one tier change of a task: the value of ch.Kind and its
// history entry in one update. For KindActual the new value is actual, for
// the others it is ch.Names (empty = cleared). The task storage implements it.
type TaskWriter interface {
	ApplyTier(ctx context.Context, taskID bson.ObjectID, ch *Change, actual *Actual) error
	// ApplyActualOnce is ApplyTier for an actual that completes the pending
	// hand-over gen: it writes only while the stored actual is still pending
	// with that Gen, and reports whether it did. A repeat of the same read, or
	// a read of a hand-over that a newer one replaced, writes nothing.
	// ApplyActualFree writes an actual of no hand-over, only while the stored
	// actual has no generation; false means a hand-over owns the actual.
	ApplyActualFree(ctx context.Context, taskID bson.ObjectID, ch *Change, actual *Actual) (bool, error)
	ApplyActualOnce(ctx context.Context, taskID bson.ObjectID, gen string, ch *Change, actual *Actual) (bool, error)
}

// The batch readers below are optional: a store that has them lets
// Service.Prime load what a list needs for P projects in a fixed number of
// queries instead of a few per project.

// ProjectRowBatch reads the tier rows of many projects at once. A project
// without a row is missing from the map.
type ProjectRowBatch interface {
	Projects(ctx context.Context, projectIDs []bson.ObjectID) (map[bson.ObjectID]*ProjectRow, error)
}

// ReadBatch reads the tier file caches of many projects at once. A project
// without a cache row is missing from the map.
type ReadBatch interface {
	GetMany(ctx context.Context, projectIDs []bson.ObjectID) (map[bson.ObjectID]*RepoRead, error)
}

// RepoBatch says which repo each project has ("" = none), by the rule of
// ProjectRepos, in a fixed number of queries. Every asked project is in the map.
type RepoBatch interface {
	ProjectReposFor(ctx context.Context, projectIDs []bson.ObjectID) (map[bson.ObjectID]string, error)
}
