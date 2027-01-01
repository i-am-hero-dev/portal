package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
)

// Kinds of a mark.
const (
	// KindHold keeps a commit, and all after it, off production.
	KindHold = "hold"
	// KindApproval lets a commit ship without an ok verdict: its scenario can
	// only be checked on production, or it has no task. With a TaskKey it is
	// also about the earlier commits of that task. It never closes a task.
	KindApproval = "approval"
)

// Mark is a hold or an approval of one commit. Marks are never deleted: a
// cleared one keeps who set it and who cleared it.
type Mark struct {
	ID        bson.ObjectID `bson:"_id,omitempty"`
	TenantID  string        `bson:"tenantID"`
	ProjectID bson.ObjectID `bson:"projectID"`
	Kind      string        `bson:"kind"`
	SHA       string        `bson:"sha"` // full
	Reason    string        `bson:"reason"`
	// TaskKey is set on an approval that the owner gave on the page of a task: it
	// accepts the work of that task up to the commit, not the commit alone.
	TaskKey string `bson:"taskKey,omitempty"`
	ByID    string `bson:"byID"`
	ByName  string `bson:"byName,omitempty"`
	// ByType is user, agent or system; empty on marks from before it was stored.
	ByType actor.Type `bson:"byType,omitempty"`
	At     time.Time  `bson:"at"`
	// RollbackID is the rollback of production that set the hold.
	RollbackID string `bson:"rollbackID,omitempty"`
	// Key is what the system set the hold for, such as the id of a finding. A project has
	// one mark per key, also after it was cleared.
	Key string `bson:"key,omitempty"`
	// RunGate is the one place per commit that is taken by an approval in force
	// of an orchestrator run, or by an approval that a person withdrew. A unique
	// index keeps it single, so the database alone decides which came first.
	RunGate bool `bson:"runGate,omitempty"`
	// ClearedAt and ClearedBy are set on a mark that is over.
	ClearedAt     *time.Time `bson:"clearedAt,omitempty"`
	ClearedByID   string     `bson:"clearedByID,omitempty"`
	ClearedByName string     `bson:"clearedByName,omitempty"`
	// ClearedByType is as ByType, empty on marks cleared before it was stored.
	ClearedByType actor.Type `bson:"clearedByType,omitempty"`
}

// OfAgent reports whether an agent set the mark. One whose author's type is not
// known counts as a person's.
func (m *Mark) OfAgent() bool { return m.ByType == actor.TypeAgent }

// Open reports whether the mark is in force.
func (m *Mark) Open() bool { return m.ClearedAt == nil }
