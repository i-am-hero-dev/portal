// Package attachment — download_link.go: one-time download links (HERO-82),
// the mirror of upload_link.go. An agent asks for one through MCP
// (attachment_download_url) and fetches the file with plain HTTP
// (curl -o), so file bytes never travel through the MCP connection. The
// link is the credential: single use, 10 minutes, bound to one attachment
// and tenant. Only its hash is stored; a used link is kept (marked) until
// the TTL index removes it, so reuse can be told apart from an unknown link.
package attachment

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// DownloadLinkTTL is how long a download link stays valid.
const DownloadLinkTTL = 10 * time.Minute

// downloadLinkKeep is how long an expired or used link is kept, so the
// handler can answer 403 / 410 instead of 404 for a while.
const downloadLinkKeep = time.Hour

// Download link errors; the handler maps them to 404 / 403 / 410.
var (
	ErrDownloadUnknown = errx.NotFound("download link is invalid; ask for a new one")
	ErrDownloadExpired = errx.Forbidden("download link expired; ask for a new one")
	ErrDownloadUsed    = errx.Conflict("download link was already used; ask for a new one")
)

type downloadLink struct {
	Hash         string        `bson:"hash"`
	TenantID     string        `bson:"tenantID"`
	AttachmentID bson.ObjectID `bson:"attachmentID"`
	ExpiresAt    time.Time     `bson:"expiresAt"`
	UsedAt       *time.Time    `bson:"usedAt,omitempty"`
}

func (s *Service) downloadLinks() *mongo.Collection {
	return s.coll.Database().Collection("attachmentDownloadLinks")
}

// EnsureDownloadLinkIndexes: unique hash; TTL removes a link an hour after
// it expires.
func (s *Service) EnsureDownloadLinkIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.downloadLinks(), []mongo.IndexModel{
		{Keys: bson.D{{Key: "hash", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "expiresAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(int32(downloadLinkKeep / time.Second))},
	}); err != nil {
		return fmt.Errorf("download link indexes: %w", err)
	}
	return nil
}

// NewDownloadLink creates a link for attachment a of the current tenant.
// The caller has checked that the requester may see a's task or project.
func (s *Service) NewDownloadLink(ctx context.Context, a *Attachment) (token string, expires time.Time, err error) {
	token = rand.Text() + rand.Text()
	expires = utc.Now().Add(DownloadLinkTTL)
	l := downloadLink{Hash: hashToken(token), TenantID: tenant.MustGet(ctx), AttachmentID: a.ID, ExpiresAt: expires}
	if _, err = s.downloadLinks().InsertOne(ctx, l); err != nil {
		return "", time.Time{}, fmt.Errorf("create download link: %w", err)
	}
	return token, expires, nil
}

// UseDownloadLink spends the link and returns the attachment with its
// bytes (read from R2 when stored there). Marking it used is one
// conditional update, so two concurrent requests cannot both download.
func (s *Service) UseDownloadLink(ctx context.Context, token string) (*Attachment, error) {
	now := utc.Now()
	var l downloadLink
	err := s.downloadLinks().FindOne(ctx, bson.D{{Key: "hash", Value: hashToken(token)}}).Decode(&l)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrDownloadUnknown
	}
	if err != nil {
		return nil, fmt.Errorf("find download link: %w", err)
	}
	if !now.Before(l.ExpiresAt) {
		return nil, ErrDownloadExpired
	}
	res, err := s.downloadLinks().UpdateOne(ctx,
		bson.D{{Key: "hash", Value: l.Hash}, {Key: "usedAt", Value: nil}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "usedAt", Value: now}}}})
	if err != nil {
		return nil, fmt.Errorf("use download link: %w", err)
	}
	if res.MatchedCount == 0 {
		return nil, ErrDownloadUsed
	}
	a, err := s.Get(tenant.Set(ctx, l.TenantID), l.AttachmentID.Hex())
	if err != nil {
		return nil, err
	}
	if err := s.loadBytes(ctx, a); err != nil {
		return nil, err
	}
	return a, nil
}

// loadBytes fills a.Data from R2 for attachments stored there.
func (s *Service) loadBytes(ctx context.Context, a *Attachment) error {
	if a.Key == "" || s.blobs == nil || len(a.Data) > 0 {
		return nil
	}
	data, err := s.blobs.Get(ctx, a.Key)
	if err != nil {
		return fmt.Errorf("read attachment: %w", err)
	}
	a.Data = data
	return nil
}

// InlineTextLimit: text files up to this size come back inline in the
// download_url result, saving the agent a second request.
const InlineTextLimit = 100 << 10

// InlineText returns the content of a small text attachment, or "" when it
// is not text or too big. It is the stored text as is (untrusted).
func (s *Service) InlineText(ctx context.Context, a *Attachment) (string, error) {
	if a.Kind() != KindText || a.Size > InlineTextLimit {
		return "", nil
	}
	full, err := s.Get(ctx, a.ID.Hex())
	if err != nil {
		return "", err
	}
	if err := s.loadBytes(ctx, full); err != nil {
		return "", err
	}
	return string(full.Data), nil
}
