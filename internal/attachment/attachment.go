// Package attachment stores files attached to tasks: screenshots, text
// notes (Markdown, plain text) and documents (PDF, Office, zip); see types.go.
// The bytes go to R2 when it is configured, otherwise into the attachment
// document itself (max 5 MB, well under MongoDB's 16 MB limit). Listing
// never loads them.
package attachment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// MaxSize is the largest accepted file.
const MaxSize = 5 << 20

// MaxPerTask bounds how many files one task (or one project) can hold.
const MaxPerTask = 50

// Errors.
var (
	ErrNotFound = errx.NotFound("attachment not found")
	ErrTooBig   = errx.Validation("a file must be 5 MB or smaller")
	ErrType     = errx.Validation("attach images (PNG, JPEG, WebP, GIF), text (.md, .txt, .csv, .json, .yaml) or documents (PDF, DOCX, XLSX, PPTX, ODT, ODS, HTML, ZIP — download only)")
	ErrTooMany  = errx.Validation("a task or project can hold at most 50 files")
)

// Attachment is one stored file. Data is omitted when listing.
type Attachment struct {
	ID       bson.ObjectID `bson:"_id,omitempty"`
	TenantID string        `bson:"tenantID"`
	// Exactly one of TaskID and ProjectID is set: a file belongs either to
	// one task or to a project (shared by all its tasks, e.g. a meeting
	// transcript).
	TaskID      bson.ObjectID `bson:"taskID,omitempty"`
	ProjectID   bson.ObjectID `bson:"projectID,omitempty"`
	Name        string        `bson:"name"`
	ContentType string        `bson:"contentType"`
	Size        int           `bson:"size"`
	Author      string        `bson:"author"`
	CreatedAt   time.Time     `bson:"createdAt"`
	// Key is the object key in R2 (new attachments when R2 is configured);
	// Data holds the bytes for attachments stored in MongoDB.
	Key  string `bson:"key,omitempty"`
	Data []byte `bson:"data,omitempty"`
}

// Service stores and serves attachments.
type Service struct {
	coll    *mongo.Collection
	blobs   Blobs                // nil: bytes stay in MongoDB
	watcher task.Watcher         // agent inbox; nil: nobody is told
	plan    entitlements.Checker // storage cap of the plan; nil: none (HERO-260)
}

// New creates the service on the "attachments" collection.
func New(s *mg.Session) *Service { return &Service{coll: s.Collection("attachments")} }

// WithBlobs stores new attachments' bytes in blobs (R2) instead of MongoDB.
func (s *Service) WithBlobs(b Blobs) *Service {
	s.blobs = b
	return s
}

// WithWatcher tells w about files added to a task (agent inbox, HERO-91).
func (s *Service) WithWatcher(w task.Watcher) *Service {
	s.watcher = w
	return s
}

// URL returns a short-lived external link for an R2-stored attachment, or
// "" when the bytes are in MongoDB (served by the app itself).
func (s *Service) URL(ctx context.Context, a *Attachment) (string, error) {
	if a.Key == "" || s.blobs == nil {
		return "", nil
	}
	return s.blobs.URL(ctx, a.Key, a.Name, a.Kind() == KindImage)
}

// EnsureIndexes: list a task's attachments by tenant, oldest first.
func (s *Service) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}, {Key: "createdAt", Value: 1}}},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}, {Key: "createdAt", Value: 1}}},
	}); err != nil {
		return fmt.Errorf("attachment indexes: %w", err)
	}
	return nil
}

// Add stores a file for a task. The caller has already checked that the
// task exists for this tenant.
func (s *Service) Add(ctx context.Context, taskID bson.ObjectID, name string, data []byte) (*Attachment, error) {
	return s.store(ctx, taskID, bson.ObjectID{}, name, data)
}

// store stores a file for a task or (taskID zero) a project. The limits and
// the R2 key layout are the same for both owners.
func (s *Service) store(ctx context.Context, taskID, projectID bson.ObjectID, name string, data []byte) (*Attachment, error) {
	ct, ext, err := validate(name, data)
	if err != nil {
		return nil, err
	}
	if err = s.checkPlan(ctx, len(data)); err != nil {
		return nil, err
	}
	tid := tenant.MustGet(ctx)
	ownerKey, ownerID := "taskID", taskID
	if projectID != (bson.ObjectID{}) {
		ownerKey, ownerID = "projectID", projectID
	}
	n, err := s.coll.CountDocuments(ctx, mg.MustWithTenant(ctx, bson.D{{Key: ownerKey, Value: ownerID}}))
	if err != nil {
		return nil, fmt.Errorf("count attachments: %w", err)
	}
	if n >= MaxPerTask {
		return nil, ErrTooMany
	}
	who := actor.FromContext(ctx, tid)
	author := actor.DisplayName(who.Type, who.Name, who.ID)
	a := &Attachment{
		ID: bson.NewObjectID(), TenantID: tid, TaskID: taskID, ProjectID: projectID, Name: cleanName(name, ext), ContentType: ct,
		Size: len(data), Author: author, CreatedAt: utc.Now(), Data: data,
	}
	if s.blobs != nil {
		// Object first, record second: a failed insert leaves an orphan
		// object (harmless), never a record pointing at nothing.
		a.Key = tid + "/" + ownerID.Hex() + "/" + a.ID.Hex() + ext
		if err := s.blobs.Put(ctx, a.Key, ct, data); err != nil {
			return nil, err
		}
		a.Data = nil
	}
	if _, err := s.coll.InsertOne(ctx, a); err != nil {
		return nil, fmt.Errorf("insert attachment: %w", err)
	}
	if s.watcher != nil && !taskID.IsZero() {
		s.watcher.TaskChanged(ctx, task.Change{TaskID: taskID, Kind: task.ChangeAttachment, Text: a.Name})
	}
	a.Data = nil
	return a, nil
}

// List returns a task's attachments without their bytes.
func (s *Service) List(ctx context.Context, taskID bson.ObjectID) ([]*Attachment, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "taskID", Value: taskID}}),
		options.Find().SetSort(bson.D{{Key: "createdAt", Value: 1}}).SetProjection(bson.D{{Key: "data", Value: 0}}))
	if err != nil {
		return nil, fmt.Errorf("list attachments: %w", err)
	}
	out := []*Attachment{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode attachments: %w", err)
	}
	return out, nil
}

// Get loads one attachment with its bytes (tenant-scoped).
func (s *Service) Get(ctx context.Context, id string) (*Attachment, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, ErrNotFound
	}
	var a Attachment
	err = s.coll.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: oid}})).Decode(&a)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get attachment: %w", err)
	}
	return &a, nil
}

// Delete removes one attachment and returns it (so the caller can
// re-render the owner's panel). The caller has already checked access.
func (s *Service) Delete(ctx context.Context, id string) (*Attachment, error) {
	a, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if _, err := s.coll.DeleteOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: a.ID}})); err != nil {
		return nil, fmt.Errorf("delete attachment: %w", err)
	}
	if a.Key != "" && s.blobs != nil {
		// The record is gone, so the image is unreachable either way; a
		// failed object delete only leaves storage to clean up later.
		if err := s.blobs.Delete(ctx, a.Key); err != nil {
			return a, nil //nolint:nilerr // see comment above
		}
	}
	return a, nil
}

// cleanName keeps a short, safe file name for display and download.
func cleanName(name, ext string) string {
	name = strings.TrimSpace(name)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == '"' || r == 0x7f {
			return -1 // drop control characters and quotes
		}
		return r
	}, name)
	if r := []rune(name); len(r) > 80 {
		name = string(r[:80])
	}
	if name == "" || name == "image.png" || name == "blob" {
		name = "screenshot-" + utc.Now().Format("2006-01-02-150405") + ext
	}
	return name
}
