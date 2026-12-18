// Package project — prd.go declares the project PRD: the document that says
// why a project exists, for whom and how it earns. Agents read it so they
// work as product engineers, not only as developers; only the owner writes it.
package project

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/errx"
)

// PRD errors.
var (
	ErrPRDTooLong       = errx.Validation("PRD is too long")
	ErrPRDReasonTooLong = errx.Validation("reason must be 300 characters or less")
	// ErrPRDOwnerOnly keeps agents from rewriting a project's purpose to fit
	// their own work; they propose changes to the owner instead.
	ErrPRDOwnerOnly = errx.Forbidden("only the owner can change the PRD")
	// ErrPRDOnlyHeadings stops an untouched section template from being
	// saved as the project's purpose.
	ErrPRDOnlyHeadings = errx.Validation("write at least one section: the PRD has only headings")
	ErrPRDNoDraft      = errx.NotFound("there is no PRD draft to accept or reject")
	ErrPRDDraftEmpty   = errx.Validation("PRD draft text is required")
	// ErrPRDDraftChanged: a new draft came in after the page was loaded;
	// the owner reviews the new one instead of accepting it unseen.
	ErrPRDDraftChanged = errx.Conflict("the draft changed while you were reading it; review the new one")
	// ErrPRDChanged: the PRD was saved elsewhere after the editor opened.
	ErrPRDChanged = errx.Conflict("the PRD changed since you opened the editor; copy your text, reload and edit again")
)

// ownerSessionKey marks a context that comes from the owner's signed-in web
// session (the Goals page handlers set it). The actor type alone is not
// enough: a context without an actor falls back to "user".
type ownerSessionKey struct{}

// WithOwnerSession marks ctx as the owner's web session. Only handlers
// behind the session middleware call it.
func WithOwnerSession(ctx context.Context) context.Context {
	return context.WithValue(ctx, ownerSessionKey{}, true)
}

// IsOwnerSession reports whether WithOwnerSession marked ctx.
func IsOwnerSession(ctx context.Context) bool {
	v, ok := ctx.Value(ownerSessionKey{}).(bool)
	return ok && v
}

// PRDService reads and saves project PRDs. It is separate from Service so the
// PRD has its own small surface (and its own storage) instead of growing the
// general project update.
type PRDService interface {
	// SavePRD replaces the PRD text and records a version. Owner only.
	// base is the PRDToken the editor was opened on; a different current
	// PRD gives ErrPRDChanged. Saving the same text again is a no-op.
	SavePRD(ctx context.Context, projectID, text, reason, base string) (*model.Project, error)
	// PRDVersions lists saved versions, newest first.
	PRDVersions(ctx context.Context, projectID string) ([]*model.PRDVersion, error)
	// LatestPRDVersion is the newest saved version (what the PRD in force came
	// from), or nil when none was ever saved.
	LatestPRDVersion(ctx context.Context, projectID string) (*model.PRDVersion, error)
	// ProposePRD stores a draft for the owner; it replaces an earlier draft
	// and leaves the PRD itself unchanged. Agents may call it.
	ProposePRD(ctx context.Context, projectID, text, note string) (*model.Project, error)
	// AcceptPRDDraft makes the draft named by token (PRDDraft.Token) the PRD
	// as a new version. Owner only; another draft gives ErrPRDDraftChanged.
	AcceptPRDDraft(ctx context.Context, projectID, token string) (*model.Project, error)
	// RejectPRDDraft drops the draft named by token. Owner only.
	RejectPRDDraft(ctx context.Context, projectID, token string) (*model.Project, error)
}

// PRDStorage persists the current PRD on the project and its versions.
type PRDStorage interface {
	// SetPRD writes the current text and time on the project document only,
	// if its prdUpdatedAt is still prev (nil = no PRD); else ErrPRDChanged.
	SetPRD(ctx context.Context, p *model.Project, prev *time.Time) error
	// SetDraft replaces the draft on the project.
	SetDraft(ctx context.Context, projectID bson.ObjectID, d *model.PRDDraft) error
	// ClearDraft removes the draft only if it is still the one proposed at
	// proposedAt; it reports whether it removed it.
	ClearDraft(ctx context.Context, projectID bson.ObjectID, proposedAt time.Time) (bool, error)
	// CreateVersion appends a version; ChangedAt is set by the storage.
	CreateVersion(ctx context.Context, v *model.PRDVersion) error
	// DeleteVersion removes a version whose PRD save then failed.
	DeleteVersion(ctx context.Context, id bson.ObjectID) error
	// FindVersions returns the newest versions of one project first, at
	// most limit of them.
	FindVersions(ctx context.Context, projectID bson.ObjectID, limit int64) ([]*model.PRDVersion, error)
	EnsureIndexes(ctx context.Context) error
}
