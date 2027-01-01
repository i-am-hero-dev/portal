// Package assistant is the hub side of the task assistant: it keeps the
// conversation per task, builds the context, mints a short-lived MCP
// token for each turn and relays the runner's events to the browser.
// The model itself runs in the assistant container (cmd/assistant-runner).
package assistant

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Message roles.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
	RoleError     = "error"
)

// Message is one line of a task's assistant conversation.
type Message struct {
	ID       bson.ObjectID `bson:"_id,omitempty"`
	TenantID string        `bson:"tenantID"`
	// OwnerID is the person whose turn it is: the day's budget is theirs. A
	// message from before shared tenants has none.
	OwnerID string `bson:"ownerID,omitempty"`
	// TaskID is the conversation: a task id, or a project id for the
	// project goals chat (ObjectIDs never collide across collections).
	TaskID    bson.ObjectID `bson:"taskID"`
	Role      string        `bson:"role"`
	Text      string        `bson:"text,omitempty"`
	Tool      string        `bson:"tool,omitempty"`
	Input     string        `bson:"input,omitempty"`
	Files     []FileRef     `bson:"files,omitempty"` // attached by the user
	CostUSD   float64       `bson:"costUSD,omitempty"`
	CreatedAt time.Time     `bson:"createdAt"`
}

// session remembers the runner session per task, for --resume.
type session struct {
	TenantID  string        `bson:"tenantID"`
	TaskID    bson.ObjectID `bson:"taskID"`
	SessionID string        `bson:"sessionID"`
	UpdatedAt time.Time     `bson:"updatedAt"`
}

// Conversations keeps the messages, the runner session of each conversation and what a
// person spent today (Store).
type Conversations interface {
	Add(ctx context.Context, m *Message) error
	List(ctx context.Context, taskID bson.ObjectID) ([]*Message, error)
	SpentToday(ctx context.Context) (float64, error)
	Session(ctx context.Context, taskID bson.ObjectID) string
	SetSession(ctx context.Context, taskID bson.ObjectID, id string) error
}

var _ Conversations = (*Store)(nil)

// Store persists messages and sessions (tenant-scoped).
type Store struct {
	msgs     *mongo.Collection
	sessions *mongo.Collection
}

// NewStore creates the store.
func NewStore(s *mg.Session) *Store {
	return &Store{msgs: s.Collection("assistantMessages"), sessions: s.Collection("assistantSessions")}
}

// EnsureIndexes: messages by task in order, spend by tenant and day,
// one session per task.
func (s *Store) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.msgs, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}, {Key: "createdAt", Value: 1}}},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "createdAt", Value: 1}}},
		{Keys: bson.D{{Key: "ownerID", Value: 1}, {Key: "createdAt", Value: 1}}}, // SpentToday
	}); err != nil {
		return fmt.Errorf("assistant message indexes: %w", err)
	}
	if _, err := mg.EnsureIndexes(ctx, s.sessions, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}}, Options: options.Index().SetUnique(true)},
	}); err != nil {
		return fmt.Errorf("assistant session indexes: %w", err)
	}
	return nil
}

// Add stores a message for a task of the current tenant.
func (s *Store) Add(ctx context.Context, m *Message) error {
	m.TenantID, m.OwnerID = tenant.MustGet(ctx), mg.OwnerOf(ctx)
	m.CreatedAt = utc.Now()
	res, err := s.msgs.InsertOne(ctx, m)
	if err != nil {
		return fmt.Errorf("insert assistant message: %w", err)
	}
	if oid, ok := res.InsertedID.(bson.ObjectID); ok {
		m.ID = oid
	}
	return nil
}

// List returns a task's conversation, oldest first (last 200).
func (s *Store) List(ctx context.Context, taskID bson.ObjectID) ([]*Message, error) {
	cur, err := s.msgs.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "taskID", Value: taskID}}),
		options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(200))
	if err != nil {
		return nil, fmt.Errorf("list assistant messages: %w", err)
	}
	out := []*Message{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode assistant messages: %w", err)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// SpentToday sums the person's assistant cost since UTC midnight, in all their
// tenants.
func (s *Store) SpentToday(ctx context.Context) (float64, error) {
	now := utc.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	cur, err := s.msgs.Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: mg.OwnedAnywhere(ctx, bson.D{{Key: "createdAt", Value: bson.D{{Key: "$gte", Value: start}}}})}},
		{{Key: "$group", Value: bson.D{{Key: "_id", Value: nil}, {Key: "sum", Value: bson.D{{Key: "$sum", Value: "$costUSD"}}}}}},
	})
	if err != nil {
		return 0, fmt.Errorf("sum assistant spend: %w", err)
	}
	var rows []struct {
		Sum float64 `bson:"sum"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return 0, fmt.Errorf("decode assistant spend: %w", err)
	}
	if len(rows) == 0 {
		return 0, nil
	}
	return rows[0].Sum, nil
}

// Session returns the runner session id for a task ("" when none).
func (s *Store) Session(ctx context.Context, taskID bson.ObjectID) string {
	var ss session
	if err := s.sessions.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "taskID", Value: taskID}})).Decode(&ss); err != nil {
		return ""
	}
	return ss.SessionID
}

// SetSession stores the runner session id for a task.
func (s *Store) SetSession(ctx context.Context, taskID bson.ObjectID, id string) error {
	tid := tenant.MustGet(ctx)
	_, err := s.sessions.UpdateOne(ctx, bson.D{{Key: "tenantID", Value: tid}, {Key: "taskID", Value: taskID}},
		bson.D{{Key: "$set", Value: session{TenantID: tid, TaskID: taskID, SessionID: id, UpdatedAt: utc.Now()}}},
		options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("save assistant session: %w", err)
	}
	return nil
}
