// Package contexts is the registry of GTD contexts (HERO-319): the plain
// tags ("computer", "errands/hardware") that say where or with what a task
// can be done. Every tag in iamhero is written by AI agents through MCP, and
// without a registry they invented near-duplicates (disk next to computer,
// comic next to comics). Here each context has a description and a vector
// of it, agents pick from the existing ones ranked by similarity, and a new
// one is refused when its description overlaps an existing context.
//
// key:value tags (repo:, person:, …) are not contexts and are not handled here.
package contexts

import (
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

// Duplicate rule for a new description against the closest existing one
// (cosine of bge-m3 vectors of "name: description"). Measured on prod
// (HERO-319, 2026-12-08): disk vs computer 0.67 (the owner calls them one
// context), unrelated contexts 0.51–0.59 (disk vs work-laptop 0.59, deep
// 0.54, gpu-box 0.51). So 0.80 let disk through, and 0.65 alone sits close to
// the unrelated band; the margin asks that the top match stand out.
const (
	// Threshold: from here the closest context may be a duplicate.
	Threshold = 0.65
	// Margin: ...if it is this far ahead of the second closest.
	Margin = 0.05
	// SureThreshold: from here it is a duplicate whatever the margin.
	SureThreshold = 0.80
)

// Context is one stored context of a tenant.
type Context struct {
	ID       bson.ObjectID `bson:"_id"`
	TenantID string        `bson:"tenantID"`
	// UserID is the person the context belongs to. In the MVP the tenant is
	// the signed-in user, so it equals TenantID; kept apart so a shared
	// tenant can later hold per-person contexts.
	UserID      string `bson:"userID"`
	Name        string `bson:"name"` // the tag key, normalised like model.NewTagPair
	Description string `bson:"description"`
	// NeedsDescription marks a context that exists without a description:
	// bootstrapped from tags already in use, or auto-created by the owner's
	// own tag in the web UI. create_context with its name fills it in.
	NeedsDescription bool `bson:"needsDescription,omitempty"`
	// Unchecked: created while the embedder was down, so no duplicate check
	// ran and there is no vector.
	Unchecked     bool      `bson:"unchecked,omitempty"`
	CreatedBy     string    `bson:"createdBy"`     // actor id (user id or token id)
	CreatedByType string    `bson:"createdByType"` // user, agent or system
	CreatedAt     time.Time `bson:"createdAt"`
	Model         string    `bson:"model,omitempty"` // embedding model of Vector
	Vector        []float32 `bson:"vector,omitempty"`
}

// Ranked is a context with its similarity to a query (0..1; 0 when there
// was nothing to compare, e.g. no vector).
type Ranked struct {
	Context
	Score float64
}

// embedText is what gets embedded for a context: the name carries meaning
// too ("gpu-box" alone says little, with its description it says a lot).
func embedText(name, description string) string {
	return name + ": " + description
}

// isKind reports whether err is an errx error of kind k.
func isKind(err error, k errx.Kind) bool {
	var e *errx.Error
	return errors.As(err, &e) && e.Kind() == k
}
