package page

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// MaxOpenPublicLinks is how many unused public upload links an account may
// hold at once (each lives 10 minutes).
const MaxOpenPublicLinks = 5

// ErrTooManyLinks is the answer when an account asks for more.
var ErrTooManyLinks = errx.Validation("too many unused public upload links; use one or wait 10 minutes")

// Public pages: pages that belong to the account and carry no task. They are
// for sharing with people outside the account, so the record holds no task
// key and the pages host shows them without any banner (host.go).

// NewPublicUploadLink creates a one-time upload link for a public page of the
// current tenant. A link with no task is what makes the upload public.
func (s *Service) NewPublicUploadLink(ctx context.Context, title string) (token string, expires time.Time, err error) {
	// Few open links at a time: each is a pending upload of up to 15 MB, and
	// parallel uploads are what could overshoot the page cap.
	open, err := s.links().CountDocuments(ctx, mg.MustWithTenant(ctx, bson.D{
		{Key: "taskID", Value: bson.ObjectID{}},
		{Key: fieldExpiresAt, Value: bson.D{{Key: "$gt", Value: utc.Now()}}},
	}))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("count open public upload links: %w", err)
	}
	if open >= MaxOpenPublicLinks {
		return "", time.Time{}, ErrTooManyLinks
	}
	return s.NewUploadLink(ctx, bson.ObjectID{}, "", title)
}

// ListPublic returns the account's public pages, newest first.
func (s *Service) ListPublic(ctx context.Context) ([]*Page, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "kind", Value: KindPublic}}),
		options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}))
	if err != nil {
		return nil, fmt.Errorf("list public pages: %w", err)
	}
	out := []*Page{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode public pages: %w", err)
	}
	return out, nil
}

// GetPublic loads one public page of the current tenant. A task page is
// "not found" here, so the public routes cannot touch task pages.
func (s *Service) GetPublic(ctx context.Context, id string) (*Page, error) {
	p, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if p.Kind != KindPublic {
		return nil, ErrNotFound
	}
	return p, nil
}

// PublishCopy makes a public page from a copy of a task page: same title and
// bytes, a new unguessable address, nothing of the task. It is a copy, not a
// move: the task page and its answers stay as they are, and unpublishing one
// does not touch the other.
func (s *Service) PublishCopy(ctx context.Context, taskPage *Page) (*Page, error) {
	if taskPage.Kind != KindQuestions {
		return nil, ErrNotFound
	}
	data, err := s.Bytes(ctx, taskPage)
	if err != nil {
		return nil, err
	}
	return s.create(ctx, bson.ObjectID{}, "", taskPage.Title, data)
}
