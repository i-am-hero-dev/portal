// Package attachment stores files attached to tasks: screenshots, text
// notes (Markdown, plain text) and documents (PDF, Office, zip); see types.go.
// The bytes go to R2 when it is configured, otherwise into the attachment
// document itself (max 5 MB, well under MongoDB's 16 MB limit). Listing
// never loads them.
package attachment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/objectjob"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/bytecache"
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
	Key    string `bson:"key,omitempty"`
	SHA256 string `bson:"sha256,omitempty"`
	Data   []byte `bson:"data,omitempty"`
	// Held: uploaded, but on no task yet (held.go). Then Data is set too.
	Held bool `bson:"held,omitempty"`
}

// Service stores and serves attachments.
type Service struct {
	coll         *mongo.Collection
	cache        *bytecache.Cache
	direct       objectjob.StagedUploads
	publishRun   RunPublisher
	expireHeld   func(context.Context, DirectInput) error
	deleteObject func(context.Context, string) error
	blobs        Blobs                // nil: bytes stay in MongoDB
	watcher      task.Watcher         // agent inbox; nil: nobody is told
	plan         entitlements.Checker // storage cap of the plan; nil: none (HERO-260)
}

// New creates the service on the "attachments" collection.
func New(s *mg.Session) *Service {
	return &Service{coll: s.Collection("attachments"), cache: bytecache.New(32 << 20)}
}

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

// WithObjectDeletion schedules object cleanup outside the response.
func (s *Service) WithObjectDeletion(deleteObject func(context.Context, string) error) *Service {
	s.deleteObject = deleteObject
	return s
}

// EnsureIndexes: list a task's attachments by tenant, oldest first; sum a
// tenant's sizes from the index.
func (s *Service) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}, {Key: "createdAt", Value: 1}}},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}, {Key: "createdAt", Value: 1}}},
		// StorageUsed sums size per tenant: with size in the index the sum
		// is read from the index alone and no document, with its file bytes,
		// is loaded.
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "size", Value: 1}}},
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
	return s.storeVersion(ctx, taskID, projectID, name, data, version{id: bson.NewObjectID(), at: utc.Now()})
}

func (s *Service) storeVersion(ctx context.Context, taskID, projectID bson.ObjectID, name string, data []byte, v version) (*Attachment, error) {
	ct, ext, err := validate(name, data)
	if err != nil {
		return nil, err
	}
	tid := tenant.MustGet(ctx)
	ownerKey, ownerID := "taskID", taskID
	if projectID != (bson.ObjectID{}) {
		ownerKey, ownerID = "projectID", projectID
	}
	if v.held {
		ownerKey, ownerID = "_id", v.id
	}
	who := actor.FromContext(ctx, tid)
	author := actor.DisplayName(who.Type, who.Name, who.ID)
	a := &Attachment{
		ID: v.id, TenantID: tid, TaskID: taskID, ProjectID: projectID, Name: cleanName(name, ext), ContentType: ct,
		Size: len(data), Author: author, CreatedAt: v.at, Data: data, Held: v.held,
	}
	var old []*Attachment // the files this one replaces make room for it
	if v.replace {
		if old, err = s.sameName(ctx, a); err != nil {
			return nil, err
		}
		if slices.ContainsFunc(old, func(b *Attachment) bool { return byAge(b, a) > 0 }) {
			a.Data = nil
			return a, nil // a later upload is in already: nothing to store or to refuse
		}
	}
	if err = s.checkPlan(ctx, len(data)-totalSize(old)); err != nil {
		return nil, err
	}
	n, err := s.coll.CountDocuments(ctx, mg.MustWithTenant(ctx, bson.D{{Key: ownerKey, Value: ownerID}}))
	if err != nil {
		return nil, fmt.Errorf("count attachments: %w", err)
	}
	if n-int64(len(old)) >= MaxPerTask {
		return nil, ErrTooMany
	}
	if s.blobs != nil {
		sum := sha256.Sum256(data)
		a.SHA256 = hex.EncodeToString(sum[:])
		// Object first, record second: a failed insert leaves an orphan
		// object (harmless), never a record pointing at nothing.
		a.Key = tid + "/" + ownerID.Hex() + "/" + a.ID.Hex() + "/" + a.SHA256 + ext
		if err := s.blobs.Put(ctx, a.Key, ct, data); err != nil {
			return nil, err
		}
		if !v.held {
			a.Data = nil
		}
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
		remove := s.deleteObject
		if remove == nil {
			remove = s.blobs.Delete
		}
		if err := remove(ctx, a.Key); err != nil {
			return a, nil //nolint:nilerr // see comment above
		}
	}
	return a, nil
}
