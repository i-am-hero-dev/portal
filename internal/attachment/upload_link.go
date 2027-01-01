// Package attachment — upload_link.go: one-time upload links. An agent
// asks for one through MCP (attachment_upload_url) and POSTs the file to
// it with plain HTTP, so file bytes never travel through the MCP
// connection. The link is the credential: single use, 10 minutes, bound
// to one task or project and tenant. Only its hash is stored.
package attachment

import (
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
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// UploadLinkTTL is how long a link stays valid.
const UploadLinkTTL = 10 * time.Minute

// ErrLinkInvalid: unknown, used or expired link.
var ErrLinkInvalid = errx.NotFound("upload link is invalid, used or expired; ask for a new one")

type uploadLink struct {
	ID       bson.ObjectID `bson:"_id,omitempty"`
	Direct   *directUpload `bson:"direct,omitempty"`
	Run      *RunUpload    `bson:"run,omitempty"`
	Hash     string        `bson:"hash"`
	TenantID string        `bson:"tenantID"`
	TaskID   bson.ObjectID `bson:"taskID,omitempty"`
	// ProjectID is set instead of TaskID for a link that attaches to a project.
	ProjectID bson.ObjectID `bson:"projectID,omitempty"`
	// Held: the file belongs to nothing yet (held.go).
	Held      bool        `bson:"held,omitempty"`
	Actor     actor.Actor `bson:"actor"`
	ExpiresAt time.Time   `bson:"expiresAt"`
}

func (s *Service) links() *mongo.Collection {
	return s.coll.Database().Collection("attachmentUploadLinks")
}

// EnsureLinkIndexes: unique hash, TTL cleanup of expired links.
func (s *Service) EnsureLinkIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.links(), []mongo.IndexModel{
		{Keys: bson.D{{Key: "hash", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "expiresAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
	}); err != nil {
		return fmt.Errorf("upload link indexes: %w", err)
	}
	return nil
}

// NewUploadLink creates a link for a task of the current tenant (the
// caller checked the task) and returns its secret token.
func (s *Service) NewUploadLink(ctx context.Context, taskID bson.ObjectID) (token string, expires time.Time, err error) {
	return s.newLink(ctx, &uploadLink{TaskID: taskID})
}

// NewProjectUploadLink is NewUploadLink for a project's files.
func (s *Service) NewProjectUploadLink(ctx context.Context, projectID bson.ObjectID) (token string, expires time.Time, err error) {
	return s.newLink(ctx, &uploadLink{ProjectID: projectID})
}

func (s *Service) newLink(ctx context.Context, l *uploadLink) (token string, expires time.Time, err error) {
	tid := tenant.MustGet(ctx)
	token = rand.Text() + rand.Text()
	expires = utc.Now().Add(UploadLinkTTL)
	l.Hash, l.TenantID, l.Actor, l.ExpiresAt = hashToken(token), tid, actor.FromContext(ctx, tid), expires
	_, err = s.links().InsertOne(ctx, *l)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("create upload link: %w", err)
	}
	return token, expires, nil
}

// AddWithLink uses up a link and stores the file as its creator.
func (s *Service) AddWithLink(ctx context.Context, token, name string, data []byte) (*Attachment, error) {
	var l uploadLink
	err := s.links().FindOneAndDelete(ctx, bson.D{
		{Key: "hash", Value: hashToken(token)},
		{Key: "direct", Value: bson.D{{Key: "$exists", Value: false}}},
		{Key: "run", Value: bson.D{{Key: "$exists", Value: false}}},
		{Key: "expiresAt", Value: bson.D{{Key: "$gt", Value: utc.Now()}}},
	}).Decode(&l)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrLinkInvalid
	}
	if err != nil {
		return nil, fmt.Errorf("use upload link: %w", err)
	}
	ctx = actor.Set(tenant.Set(ctx, l.TenantID), l.Actor)
	return s.store(ctx, l.TaskID, l.ProjectID, name, data)
}

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}
