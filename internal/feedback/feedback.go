// Package feedback collects reports from agents about iamhero itself: a
// tool that failed or behaved oddly, missing capabilities, confusing data.
// Agents send them through the MCP send_feedback tool; the owner reads them
// on Settings → Feedback. Reports are tenant data like tasks: a user sees
// only what agents working for them reported (no admin view yet).
package feedback

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Kinds of feedback.
const (
	KindBug       = "bug"       // something is broken or returned an error
	KindMissing   = "missing"   // a tool or field the agent needed does not exist
	KindConfusing = "confusing" // works, but the result or docs were misleading
	KindIdea      = "idea"
)

// IsValidKind reports whether k is a known kind.
func IsValidKind(k string) bool {
	return k == KindBug || k == KindMissing || k == KindConfusing || k == KindIdea
}

// Item is one report.
type Item struct {
	ID       bson.ObjectID `bson:"_id,omitempty"`
	TenantID string        `bson:"tenantID"`
	Kind     string        `bson:"kind"`
	Title    string        `bson:"title"`
	Body     string        `bson:"body"`
	// Tool and TaskKey say where it happened (both optional); Page is the
	// app path a person sent it from (web Feedback button, HERO-134).
	Tool    string     `bson:"tool,omitempty"`
	TaskKey string     `bson:"taskKey,omitempty"`
	Page    string     `bson:"page,omitempty"`
	Images  []ImageRef `bson:"images,omitempty"` // pasted screenshots

	// Reporter is the actor who sent it (an agent token name, usually).
	Reporter string `bson:"reporter"`
	// ReporterID is the actor id (the API token id for agents); list_feedback
	// shows an agent only its own reports by it.
	ReporterID   string    `bson:"reporterID,omitempty"`
	ReporterType string    `bson:"reporterType"`
	CreatedAt    time.Time `bson:"createdAt"`
	// Status is set by a developer when replying; "" means open.
	Status string `bson:"status,omitempty"`
	// Reply is the developer's answer, shown to the reporter.
	Reply     string     `bson:"reply,omitempty"`
	RepliedBy string     `bson:"repliedBy,omitempty"` // developer email
	RepliedAt *time.Time `bson:"repliedAt,omitempty"`
}

// Statuses a developer can set. Open is the zero value.
const (
	StatusOpen     = "open"
	StatusFixed    = "fixed"
	StatusWontFix  = "wontfix"
	StatusNeedInfo = "need_info"
)

// IsValidStatus reports whether st is a known status.
func IsValidStatus(st string) bool {
	return st == StatusOpen || st == StatusFixed || st == StatusWontFix || st == StatusNeedInfo
}

// State returns the status with open filled in.
func (it *Item) State() string {
	if it.Status == "" {
		return StatusOpen
	}
	return it.Status
}

// Closed reports whether the report needs no more work.
func (it *Item) Closed() bool { return it.Status == StatusFixed || it.Status == StatusWontFix }

// Input is a new report.
type Input struct {
	Kind, Title, Body, Tool, TaskKey, Page string
	// Reporter names a person sending from the web (their email); empty =
	// the context actor's name (agents).
	Reporter string
}

// Limits keep one report readable.
const (
	maxTitle = 200
	maxBody  = 10000
)

// Service stores and lists reports.
type Service struct {
	coll *mongo.Collection
	// devs decides who may read every account's reports and reply from an
	// API token (MCP); nil = nobody. Set with SetDevelopers.
	devs *developers
	// notify pushes "the list changed" to open pages; nil = off (HERO-320).
	notify Notifier
}

// New creates the service on the "feedback" collection.
func New(s *mg.Session) *Service { return &Service{coll: s.Collection("feedback")} }

// EnsureIndexes: list by tenant, newest first.
func (s *Service) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "createdAt", Value: -1}}},
	})
	if err != nil {
		return fmt.Errorf("feedback indexes: %w", err)
	}
	return s.ensureImageIndexes(ctx)
}

// Send stores a report from the context actor.
func (s *Service) Send(ctx context.Context, in Input) (*Item, error) {
	kind := strings.TrimSpace(in.Kind)
	if kind == "" {
		kind = KindBug
	}
	if !IsValidKind(kind) {
		return nil, errx.Validation("kind must be bug, missing, confusing or idea")
	}
	title, body := strings.TrimSpace(in.Title), strings.TrimSpace(in.Body)
	if title == "" || len([]rune(title)) > maxTitle {
		return nil, errx.Validation("title is required, max 200 characters")
	}
	if len([]rune(body)) > maxBody {
		return nil, errx.Validation("body must be 10000 characters or fewer")
	}
	tid := tenant.MustGet(ctx)
	who := actor.FromContext(ctx, tid)
	name := strings.TrimSpace(in.Reporter)
	if name == "" {
		name = who.Name
	}
	if name == "" {
		name = who.ID
	}
	it := &Item{
		TenantID: tid, Kind: kind, Title: title, Body: body,
		Tool: strings.TrimSpace(in.Tool), TaskKey: strings.TrimSpace(in.TaskKey), Page: cleanPage(in.Page),
		Reporter: name, ReporterID: who.KeyID(), ReporterType: string(who.Type), CreatedAt: utc.Now(),
	}
	res, err := s.coll.InsertOne(ctx, it)
	if err != nil {
		return nil, fmt.Errorf("insert feedback: %w", err)
	}
	if oid, ok := res.InsertedID.(bson.ObjectID); ok {
		it.ID = oid
	}
	s.changed(tid)
	return it, nil
}

// List returns the tenant's reports, newest first.
func (s *Service) List(ctx context.Context) ([]*Item, error) {
	return s.find(ctx, mg.MustWithTenant(ctx, bson.D{}))
}

// ListMine returns only the reports the calling actor sent, newest first.
// Agents use it (list_feedback): a report can name tasks of any area, and
// an agent limited to the work area must not read about home tasks through
// another agent's report. Reports stored before reporterID existed are
// matched by the reporter name, which is the token name.
func (s *Service) ListMine(ctx context.Context) ([]*Item, error) {
	tid := tenant.MustGet(ctx)
	who := actor.FromContext(ctx, tid)
	mine := bson.A{bson.D{{Key: "reporterID", Value: who.KeyID()}}}
	if who.Name != "" {
		mine = append(mine, bson.D{
			{Key: "reporterID", Value: bson.D{{Key: "$exists", Value: false}}},
			{Key: "reporter", Value: who.Name},
		})
	}
	return s.find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "$or", Value: mine}}))
}

// ListAll returns reports from every account, newest first. For
// developers only: the caller (handler) checks the developer allowlist.
func (s *Service) ListAll(ctx context.Context) ([]*Item, error) {
	return s.find(ctx, bson.D{})
}

func (s *Service) find(ctx context.Context, filter bson.D) ([]*Item, error) {
	cur, err := s.coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(300))
	if err != nil {
		return nil, fmt.Errorf("list feedback: %w", err)
	}
	items := []*Item{}
	if err := cur.All(ctx, &items); err != nil {
		return nil, fmt.Errorf("decode feedback: %w", err)
	}
	return items, nil
}

// ErrNotFound is returned for unknown reports.
var ErrNotFound = errx.NotFound("feedback not found")

// Reply sets the status and answer on any account's report. For
// developers only: the caller checks the developer allowlist.
func (s *Service) Reply(ctx context.Context, id, status, reply, by string) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return ErrNotFound
	}
	if !IsValidStatus(status) {
		return errx.Validation("status must be open, fixed, wontfix or need_info")
	}
	reply = strings.TrimSpace(reply)
	if len([]rune(reply)) > maxBody {
		return errx.Validation("reply must be 10000 characters or fewer")
	}
	now := utc.Now()
	err = s.applyReply(ctx, bson.D{{Key: "_id", Value: oid}}, bson.D{{Key: "$set", Value: bson.D{
		{Key: "status", Value: status},
		{Key: "reply", Value: reply},
		{Key: "repliedBy", Value: by},
		{Key: "repliedAt", Value: now},
	}}})
	if errors.Is(err, mongo.ErrNoDocuments) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("reply feedback: %w", err)
	}
	return nil
}
