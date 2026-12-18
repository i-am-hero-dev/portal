package page

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Service stores page metadata in MongoDB and the bytes in Blobs.
type Service struct {
	coll  *mongo.Collection
	blobs Blobs
	// notify tells open task pages that the page list changed (live push);
	// nil in tests.
	notify func(tenantID, taskID string)
	// plan is the storage cap of the account (WithEntitlements); nil = none.
	plan entitlements.Checker
	// limiter brakes how fast one account may publish (WithLimiter); nil = no brake.
	limiter entitlements.RateLimiter
	// beforeFence runs between the insert and the lock check; tests make a
	// holder slow there. nil in production.
	beforeFence func()
	// lease overrides the publishing lock's lease in tests; 0 = lockLease.
	lease time.Duration
	// audit records saved answers (WithAudit); nil = none.
	audit AuditLog
	// log reports what cannot be returned to a caller (a page record that could
	// not be taken back out); never nil.
	log *zap.Logger
	// insert replaces the record insert in tests (an insert that errors after writing).
	insert func(ctx context.Context, p *Page) error
	// dropRecord removes a page record after a lost lock; tests make it fail.
	// nil = delete from the collection.
	dropRecord func(ctx context.Context, id bson.ObjectID) error
}

// New creates the service on the "pages" collection.
func New(s *mg.Session, blobs Blobs) *Service {
	return &Service{coll: s.Collection("pages"), blobs: blobs, log: zap.NewNop()}
}

// WithLogger sets the logger for the cases a caller cannot be told about.
func (s *Service) WithLogger(l *zap.Logger) *Service {
	s.log = l
	return s
}

// SetNotifier sets the live-push callback.
func (s *Service) SetNotifier(fn func(tenantID, taskID string)) { s.notify = fn }

// EnsureIndexes: the slug is unique (it is the public key), and a task's
// pages are listed oldest first.
func (s *Service) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "slug", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}, {Key: "createdAt", Value: 1}}},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "kind", Value: 1}, {Key: "createdAt", Value: -1}}},
	}); err != nil {
		return fmt.Errorf("page indexes: %w", err)
	}
	if err := s.ensureAnswerIndexes(ctx); err != nil {
		return err
	}
	if err := s.ensureTakedownIndexes(ctx); err != nil {
		return err
	}
	if err := s.ensureLockIndexes(ctx); err != nil {
		return err
	}
	return s.ensureLinkIndexes(ctx)
}

// create stores a validated page for a task of the current tenant. Object
// first, record second: a failed insert leaves an orphan object (harmless),
// never a record that points at nothing.
// A zero taskID publishes a public page (kind "p"): no task, own cap.
func (s *Service) create(ctx context.Context, taskID bson.ObjectID, taskKey, title string, data []byte) (*Page, error) {
	tid := tenant.MustGet(ctx)
	kind, capFilter, limit, errFull := KindQuestions, bson.D{{Key: "taskID", Value: taskID}}, MaxPerTask, ErrTooMany
	if taskID.IsZero() {
		kind, capFilter, limit, errFull = KindPublic, bson.D{{Key: "kind", Value: KindPublic}}, MaxPublic, ErrTooManyP
	}
	// The brake and the account switch first: a refused account must not even
	// get its bytes stored.
	if err := s.admit(ctx, tid); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	p := &Page{
		ID: bson.NewObjectID(), TenantID: tid, TaskID: taskID, TaskKey: taskKey, Kind: kind,
		Slug: newSlug(), Title: title, Version: 1, Size: len(data), SHA256: hex.EncodeToString(sum[:]),
		CreatedBy: actor.FromContext(ctx, tid), CreatedAt: utc.Now(),
	}
	p.StorageKey = fmt.Sprintf("pages/%s/%s/%d.html", tid, p.ID.Hex(), p.Version)
	// The slow part, the object upload, runs outside the account's lock so a
	// lease cannot run out under it. If the caps then refuse the page, the
	// object is deleted again.
	if err := s.blobs.Put(ctx, p.StorageKey, data); err != nil {
		return nil, err
	}
	if err := s.commit(ctx, p, capFilter, limit, errFull); err != nil {
		var kept *recordKeptError
		if errors.As(err, &kept) {
			// The record may still exist, so its bytes must too: a record with
			// its bytes is safe, a record without them is a broken page.
			s.log.Error("page record could not be inserted or removed; its object is kept",
				zap.String("page", p.ID.Hex()), zap.String("tenant", p.TenantID), zap.Error(kept.err))
			return nil, err
		}
		// Best effort: an object left behind is an orphan nobody can reach.
		_ = s.blobs.Delete(context.WithoutCancel(ctx), p.StorageKey) //nolint:errcheck // orphan is harmless
		return nil, err
	}
	s.tell(tid, taskID)
	return p, nil
}

// tell pushes a page-list change to open task pages; a public page has no task page.
func (s *Service) tell(tenantID string, taskID bson.ObjectID) {
	if s.notify != nil && !taskID.IsZero() {
		s.notify(tenantID, taskID.Hex())
	}
}

// List returns a task's pages, oldest first.
func (s *Service) List(ctx context.Context, taskID bson.ObjectID) ([]*Page, error) {
	if taskID.IsZero() {
		return nil, ErrNotFound // public pages are listed by ListPublic, never as a task's
	}
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "taskID", Value: taskID}}),
		options.Find().SetSort(bson.D{{Key: "createdAt", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("list pages: %w", err)
	}
	out := []*Page{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode pages: %w", err)
	}
	return out, nil
}

// Get loads one page of the current tenant by id.
func (s *Service) Get(ctx context.Context, id string) (*Page, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, ErrNotFound
	}
	return s.findOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: oid}}))
}

// BySlug finds a page of either kind by its slug. It is for the pages host,
// which knows no user and no tenant: the page record is what names the tenant,
// and the host checks the kind against the path prefix it was asked on.
func (s *Service) BySlug(ctx context.Context, slug string) (*Page, error) {
	if !validSlug(slug) {
		return nil, ErrNotFound
	}
	p, err := s.findOne(ctx, bson.D{{Key: "slug", Value: slug}})
	if err != nil {
		return nil, err
	}
	// A switched-off page is gone for every visitor of the pages host.
	if p.DisabledAt != nil {
		return nil, ErrNotFound
	}
	return p, nil
}

func (s *Service) findOne(ctx context.Context, filter bson.D) (*Page, error) {
	var p Page
	err := s.coll.FindOne(ctx, filter).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get page: %w", err)
	}
	return &p, nil
}

// Bytes reads the HTML of p.
func (s *Service) Bytes(ctx context.Context, p *Page) ([]byte, error) {
	return s.blobs.Get(ctx, p.StorageKey)
}

// Delete unpublishes a page of the current tenant: the record goes first, so
// the slug answers 404 at once; a failed object delete only leaves an orphan.
func (s *Service) Delete(ctx context.Context, id string) (*Page, error) {
	p, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if _, err := s.coll.DeleteOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: p.ID}})); err != nil {
		return nil, fmt.Errorf("delete page: %w", err)
	}
	// Its answers go with it (best effort: they are unreachable without the page).
	_, _ = s.answerColl().DeleteMany(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "pageID", Value: p.ID}})) //nolint:errcheck // orphans are harmless
	// The record is gone, so the page is unreachable either way.
	_ = s.blobs.Delete(ctx, p.StorageKey) //nolint:errcheck // an orphan object is harmless
	s.tell(p.TenantID, p.TaskID)
	return p, nil
}
