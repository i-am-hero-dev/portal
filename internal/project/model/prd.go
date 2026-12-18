// Package model — prd.go records saved versions of a project PRD.
package model

import (
	"strconv"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// PRDMaxLen caps the PRD text. A PRD is one large document, but it is also
// sent whole to agents through get_project, so it must stay readable in one go.
const PRDMaxLen = 60000

// PRDReasonMaxLen caps the short "why I changed it" note of a version.
const PRDReasonMaxLen = 300

// PRDVersion is one saved state of a project PRD. The whole text is stored
// (not a patch), so any version reads on its own and the diff between two
// versions is computed when shown. The collection is append-only: history is
// what lets the owner see how the project's purpose moved over time.
type PRDVersion struct {
	ID        bson.ObjectID `bson:"_id,omitempty" json:"id"`
	TenantID  string        `bson:"tenantID"      json:"-"`
	ProjectID bson.ObjectID `bson:"projectID"     json:"projectID"`
	// Text is the full PRD after this save ("" when it was cleared).
	Text string `bson:"text" json:"text"`
	// Reason is the owner's short note on why the PRD changed; optional.
	Reason     string    `bson:"reason,omitempty"     json:"reason,omitempty"`
	ChangedBy  string    `bson:"changedBy"            json:"changedBy"`
	AuthorType string    `bson:"authorType"           json:"authorType"`
	AuthorName string    `bson:"authorName,omitempty" json:"authorName,omitempty"`
	ChangedAt  time.Time `bson:"changedAt"            json:"changedAt"`
}

// PRDDraft is a PRD proposed by an agent session (the goals interview) that
// is not in force until the owner accepts it. Agents never write the PRD
// itself; this is the only way their text reaches it.
type PRDDraft struct {
	Text string `bson:"text" json:"text"`
	// Note is the proposer's short summary of what it changed and why.
	Note       string    `bson:"note,omitempty"       json:"note,omitempty"`
	ProposedBy string    `bson:"proposedBy"           json:"proposedBy"`
	AuthorType string    `bson:"authorType"           json:"authorType"`
	AuthorName string    `bson:"authorName,omitempty" json:"authorName,omitempty"`
	ProposedAt time.Time `bson:"proposedAt"           json:"proposedAt"`
}

// Token names this draft for an accept or reject: the owner's click carries
// the token of the draft on screen, so a draft replaced in the meantime is
// never accepted unseen. Times are stored with millisecond precision.
func (d *PRDDraft) Token() string {
	if d == nil {
		return ""
	}
	return strconv.FormatInt(d.ProposedAt.UnixMilli(), 10)
}

// PRDToken names the PRD the editor was opened on ("0" while there is none),
// so a save over a PRD changed in another tab is refused, not lost.
func (p *Project) PRDToken() string {
	if p.PRDUpdatedAt == nil {
		return "0"
	}
	return strconv.FormatInt(p.PRDUpdatedAt.UnixMilli(), 10)
}

// PRDVersionsShown bounds the history on the Goals page; older versions stay
// stored. The service reads one more, so the oldest shown has a base to
// diff against instead of looking like the whole text was added.
const PRDVersionsShown = 100
