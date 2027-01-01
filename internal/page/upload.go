package page

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// UploadLinkTTL is how long an upload link stays valid.
const UploadLinkTTL = 10 * time.Minute

// uploadLink is a one-time credential for one page upload, the same idea as
// the attachment upload link: the agent asks for it through MCP and POSTs the
// file with plain HTTP, so the bytes never travel through the MCP
// connection. Only the hash of the token is stored. It is a separate
// collection from attachment links so a page link can never be used on the
// attachment route or the other way round.
type uploadLink struct {
	ID       bson.ObjectID `bson:"_id,omitempty"`
	Direct   *stagedPage   `bson:"direct,omitempty"`
	Hash     string        `bson:"hash"`
	TenantID string        `bson:"tenantID"`
	TaskID   bson.ObjectID `bson:"taskID"`
	TaskKey  string        `bson:"taskKey"`
	Title    string        `bson:"title"`
	// PageID, when set, makes the upload replace that page's content instead
	// of publishing a new page (replace.go).
	PageID    bson.ObjectID `bson:"pageID,omitempty"`
	Actor     actor.Actor   `bson:"actor"`
	OwnerID   string        `bson:"ownerID,omitempty"` // the person who made the link
	ExpiresAt time.Time     `bson:"expiresAt"`
}

func (s *Service) links() *mongo.Collection {
	return s.coll.Database().Collection("pageUploadLinks")
}

func (s *Service) ensureLinkIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.links(), []mongo.IndexModel{
		{Keys: bson.D{{Key: "hash", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: fieldExpiresAt, Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
	}); err != nil {
		return fmt.Errorf("page upload link indexes: %w", err)
	}
	return nil
}

// NewUploadLink creates a link for a task of the current tenant (the caller
// has checked the task) and returns its secret token.
func (s *Service) NewUploadLink(ctx context.Context, taskID bson.ObjectID, taskKey, title string) (token string, expires time.Time, err error) {
	return s.newLink(ctx, &uploadLink{TaskID: taskID, TaskKey: taskKey, Title: cleanTitle(title, "")})
}

// newLink stores l as a link of the current tenant and its caller, and
// returns the secret token.
func (s *Service) newLink(ctx context.Context, l *uploadLink) (token string, expires time.Time, err error) {
	tid := tenant.MustGet(ctx)
	token = rand.Text() + rand.Text()
	expires = utc.Now().Add(UploadLinkTTL)
	l.Hash, l.TenantID, l.Actor, l.ExpiresAt = hashToken(token), tid, actor.FromContext(ctx, tid), expires
	l.OwnerID = actor.OwnerOr(ctx, tid)
	if _, err = s.links().InsertOne(ctx, l); err != nil {
		return "", time.Time{}, fmt.Errorf("create page upload link: %w", err)
	}
	return token, expires, nil
}

// CreateWithLink uses up a link and publishes the file as its creator. The
// link is spent before the file is checked, like the attachment link: a bad
// file needs a new link, and a link can never be replayed.
func (s *Service) CreateWithLink(ctx context.Context, token, name string, data []byte) (*Page, error) {
	var l uploadLink
	err := s.links().FindOneAndDelete(ctx, bson.D{
		{Key: "hash", Value: hashToken(token)},
		{Key: "direct", Value: bson.D{{Key: "$exists", Value: false}}},
		{Key: fieldExpiresAt, Value: bson.D{{Key: "$gt", Value: utc.Now()}}},
	}).Decode(&l)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrLink
	}
	if err != nil {
		return nil, fmt.Errorf("use page upload link: %w", err)
	}
	if err := check(name, data); err != nil {
		return nil, err
	}
	ctx = l.asMaker(ctx)
	if !l.PageID.IsZero() {
		return s.replace(ctx, &l, data)
	}
	return s.create(ctx, l.TaskID, l.TaskKey, cleanTitle(l.Title, name), data)
}

// asMaker is ctx for work done for whoever made the link, also when the browser
// that uploads is signed in as somebody else. A link made before it kept its
// maker counts as the tenant's.
func (l *uploadLink) asMaker(ctx context.Context) context.Context {
	ctx = actor.Set(tenant.Set(actor.WithoutPerson(ctx), l.TenantID), l.Actor)
	return actor.WithOwner(ctx, cmp.Or(l.OwnerID, l.TenantID))
}

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}
