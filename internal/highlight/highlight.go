// Package highlight stores passages the owner marked with the highlighter
// while reading a task (HERO-86): in its description or in one of its text
// attachments. Highlights are an overlay: the markdown is never rewritten,
// so text agents write stays as they wrote it.
//
// A highlight is anchored by its text, not by DOM offsets (W3C TextQuote
// selector): Exact plus a little Prefix/Suffix context. The page finds it
// again after a reload or a small edit; when the text is gone the page
// reports it as not found, and the record is kept.
//
// They belong to the task, not to a user: the app has one user per tenant.
// A UserID can be added later without changing the anchoring.
package highlight

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Limits: a highlight is a phrase or a paragraph, not a document.
const (
	MaxExact   = 2000 // runes
	MaxContext = 64   // runes of prefix / suffix
	MaxPerTask = 200
)

// TargetDescription is the task description; "attachment:<hex id>" is one
// of the task's text attachments.
const TargetDescription = "description"

var attachmentTarget = regexp.MustCompile(`^attachment:[0-9a-f]{24}$`)

// Errors.
var (
	ErrNotFound = errx.NotFound("highlight not found")
	ErrTarget   = errx.Validation("target must be description or attachment:<id>")
	ErrExact    = errx.Validation("select some text to highlight (at most 2000 characters)")
	ErrTooMany  = errx.Validation("a task can hold at most 200 highlights")
)

// Highlight is one marked passage. All text fields are untrusted (they
// come from the page and from agent-written text); the page inserts them
// only as text nodes.
type Highlight struct {
	ID        bson.ObjectID `bson:"_id"       json:"id"`
	TenantID  string        `bson:"tenantID"  json:"-"`
	TaskID    bson.ObjectID `bson:"taskID"    json:"-"`
	Target    string        `bson:"target"    json:"target"`
	Exact     string        `bson:"exact"     json:"exact"`
	Prefix    string        `bson:"prefix,omitempty" json:"prefix,omitempty"`
	Suffix    string        `bson:"suffix,omitempty" json:"suffix,omitempty"`
	By        string        `bson:"by"        json:"by"`
	CreatedAt time.Time     `bson:"createdAt" json:"createdAt"`
}

// Service stores highlights in the "highlights" collection.
type Service struct{ coll *mongo.Collection }

// New creates the service.
func New(s *mg.Session) *Service { return &Service{coll: s.Collection("highlights")} }

// EnsureIndexes: list a task's highlights in reading order of creation.
func (s *Service) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}, {Key: "createdAt", Value: 1}}},
	}); err != nil {
		return fmt.Errorf("highlight indexes: %w", err)
	}
	return nil
}

// Input is a new highlight from the page.
type Input struct {
	Target string `json:"target"`
	Exact  string `json:"exact"`
	Prefix string `json:"prefix"`
	Suffix string `json:"suffix"`
}

// Add stores a highlight on a task. The caller has checked that the task
// exists for this tenant and inside the token's areas.
func (s *Service) Add(ctx context.Context, taskID bson.ObjectID, in Input) (*Highlight, error) {
	if in.Target != TargetDescription && !attachmentTarget.MatchString(in.Target) {
		return nil, ErrTarget
	}
	exact := in.Exact
	if strings.TrimSpace(exact) == "" || utf8.RuneCountInString(exact) > MaxExact {
		return nil, ErrExact
	}
	n, err := s.coll.CountDocuments(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "taskID", Value: taskID}}))
	if err != nil {
		return nil, fmt.Errorf("count highlights: %w", err)
	}
	if n >= MaxPerTask {
		return nil, ErrTooMany
	}
	tid := tenant.MustGet(ctx)
	h := &Highlight{
		ID: bson.NewObjectID(), TenantID: tid, TaskID: taskID, Target: in.Target, Exact: exact,
		Prefix: lastRunes(in.Prefix, MaxContext), Suffix: firstRunes(in.Suffix, MaxContext),
		By: byName(actor.FromContext(ctx, tid)), CreatedAt: utc.Now(),
	}
	if _, err := s.coll.InsertOne(ctx, h); err != nil {
		return nil, fmt.Errorf("insert highlight: %w", err)
	}
	return h, nil
}

// List returns a task's highlights, oldest first.
func (s *Service) List(ctx context.Context, taskID bson.ObjectID) ([]*Highlight, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "taskID", Value: taskID}}),
		options.Find().SetSort(bson.D{{Key: "createdAt", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("list highlights: %w", err)
	}
	out := []*Highlight{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode highlights: %w", err)
	}
	return out, nil
}

// Delete removes highlight id from task taskID (both must match, so a
// highlight of another task cannot be removed through this one).
func (s *Service) Delete(ctx context.Context, taskID bson.ObjectID, id string) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return ErrNotFound
	}
	res, err := s.coll.DeleteOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: oid}, {Key: "taskID", Value: taskID}}))
	if err != nil {
		return fmt.Errorf("delete highlight: %w", err)
	}
	if res.DeletedCount == 0 {
		return ErrNotFound
	}
	return nil
}

func byName(a actor.Actor) string {
	if a.Name != "" {
		return a.Name
	}
	if a.Type == actor.TypeUser {
		return "you"
	}
	return a.ID
}

func lastRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[len(r)-n:]
	}
	return string(r)
}

func firstRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}
