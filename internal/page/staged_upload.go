package page

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.temporal.io/sdk/worker"

	"iamhero.dev/internal/objectjob"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const stageKind = "pages"

type stagedPage struct {
	Name     string    `bson:"name"`
	Size     int       `bson:"size"`
	Version  int       `bson:"version,omitempty"`
	State    string    `bson:"state"`
	Error    string    `bson:"error,omitempty"`
	Deadline time.Time `bson:"deadline"`
}

type pageStageStore interface {
	UploadURL(context.Context, string, int, time.Duration) (string, error)
	ObjectSize(context.Context, string) (int64, error)
}

func (s *Service) stageStore() (pageStageStore, bool) {
	b, ok := s.blobs.(R2Blobs)
	if !ok {
		return nil, false
	}
	store, ok := b.r2.(pageStageStore)
	return store, ok
}

func (s *Service) WithDirectUploads(d objectjob.StagedUploads) { s.direct = d }

func (s *Service) SupportsDirectUploads() bool {
	_, ok := s.stageStore()
	return ok && s.direct != nil
}

func pageLinkFilter(token string, at time.Time) bson.D {
	return bson.D{{Key: "hash", Value: hashToken(token)}, {Key: fieldExpiresAt, Value: bson.D{{Key: "$gt", Value: at}}}}
}

func (s *Service) readStageLink(ctx context.Context, token string) (*uploadLink, error) {
	var l uploadLink
	err := s.links().FindOne(ctx, pageLinkFilter(token, utc.Now())).Decode(&l)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrLink
	}
	return &l, err
}

func pageStageInput(l *uploadLink) objectjob.StagedInput {
	return objectjob.StagedInput{TenantID: l.TenantID, LinkID: l.ID, Deadline: l.Direct.Deadline}
}

func (s *Service) prepareStage(ctx context.Context, token, name string, size int) (string, error) {
	store, ok := s.stageStore()
	if !ok || s.direct == nil {
		return "", errx.Conflict("direct page uploads are unavailable")
	}
	if size <= 0 || size > MaxSize {
		return "", ErrTooBig
	}
	l, err := s.readStageLink(ctx, token)
	if err != nil {
		return "", err
	}
	if l.Direct == nil {
		l, err = s.reserveStage(ctx, l, token, name, size)
		if err != nil {
			return "", err
		}
	}
	if l.Direct == nil || l.Direct.Name != name || l.Direct.Size != size || l.Direct.State != "pending" {
		return "", ErrLink
	}
	ttl := l.Direct.Deadline.Sub(utc.Now()).Truncate(time.Second)
	if ttl < time.Second {
		return "", ErrLink
	}
	url, err := store.UploadURL(ctx, objectjob.Key(stageKind, l.ID), size, ttl)
	if err != nil {
		return "", err
	}
	if err := s.direct.Start(ctx, pageStageInput(l)); err != nil {
		return "", fmt.Errorf("start page verification: %w", err)
	}
	return url, nil
}

func (s *Service) reserveStage(ctx context.Context, l *uploadLink, token, name string, size int) (*uploadLink, error) {
	ctx = l.asMaker(ctx)
	if err := s.admit(ctx, l.TenantID); err != nil {
		return nil, err
	}
	now := utc.Now()
	d := stagedPage{Name: name, Size: size, State: "pending", Deadline: now.Add(2 * time.Minute)}
	if l.ExpiresAt.Before(d.Deadline) {
		d.Deadline = l.ExpiresAt
	}
	if !l.PageID.IsZero() {
		p, err := s.Get(ctx, l.PageID.Hex())
		if err != nil {
			return nil, err
		}
		d.Version = p.Version
	}
	filter := append(pageLinkFilter(token, now), bson.E{Key: "direct", Value: bson.D{{Key: "$exists", Value: false}}})
	update := bson.D{{Key: "$set", Value: bson.D{{Key: "direct", Value: d}, {Key: fieldExpiresAt, Value: d.Deadline.Add(10 * time.Minute)}}}}
	err := s.links().FindOneAndUpdate(ctx, filter, update, options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(l)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return s.readStageLink(ctx, token)
	}
	return l, err
}

func stagedPageKey(l *uploadLink, version int, sum string) string {
	return fmt.Sprintf("pages/%s/%s/%d-%s-%s.html", l.TenantID, l.PageID.Hex(), version, l.ID.Hex(), sum)
}

func (s *Service) verifyStage(ctx context.Context, in objectjob.StagedInput) error {
	ctx = tenant.Set(ctx, in.TenantID)
	var l uploadLink
	err := s.links().FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: in.LinkID}, {Key: "direct.state", Value: "pending"}})).Decode(&l)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil
	}
	if err != nil {
		return err
	}
	if l.PageID.IsZero() {
		if _, getErr := s.Get(ctx, l.ID.Hex()); !errors.Is(getErr, ErrNotFound) {
			if getErr != nil {
				return getErr
			}
			return s.finishStage(ctx, in, "ready", "")
		}
	}
	store, ok := s.stageStore()
	if !ok {
		return errx.Conflict("direct page uploads are unavailable")
	}
	key := objectjob.Key(stageKind, l.ID)
	size, err := store.ObjectSize(ctx, key)
	if err != nil {
		return err
	}
	if size != int64(l.Direct.Size) || size > MaxSize {
		return s.finishStage(ctx, in, "failed", ErrTooBig.Error())
	}
	data, err := s.blobs.Get(ctx, key)
	if err != nil {
		return err
	}
	if len(data) != l.Direct.Size {
		return s.finishStage(ctx, in, "failed", "uploaded size changed")
	}
	if checkErr := check(l.Direct.Name, data); checkErr != nil {
		return s.finishStage(ctx, in, "failed", checkErr.Error())
	}
	ctx = l.asMaker(ctx)
	if l.PageID.IsZero() {
		_, err = s.createWithID(ctx, l.TaskID, l.TaskKey, cleanTitle(l.Title, l.Direct.Name), data, l.ID)
	} else {
		_, err = s.replace(ctx, &l, data)
	}
	if err != nil {
		if code := errx.HTTPStatus(err); code >= 400 && code < 500 {
			return s.finishStage(ctx, in, "failed", err.Error())
		}
		return err
	}
	return s.finishStage(ctx, in, "ready", "")
}

func (s *Service) finishStage(ctx context.Context, in objectjob.StagedInput, state, reason string) error {
	filter := mg.MustWithTenant(tenant.Set(ctx, in.TenantID), bson.D{{Key: "_id", Value: in.LinkID}, {Key: "direct.state", Value: "pending"}})
	_, err := s.links().UpdateOne(ctx, filter,
		bson.D{{Key: "$set", Value: bson.D{{Key: "direct.state", Value: state}, {Key: "direct.error", Value: reason}}}})
	return err
}

func RegisterDirectUploads(w worker.Worker, s *Service) {
	objectjob.RegisterStaging(w, stageKind, s.verifyStage,
		func(ctx context.Context, in objectjob.StagedInput, reason string) error {
			return s.finishStage(ctx, in, "failed", reason)
		},
		func(ctx context.Context, in objectjob.StagedInput) error {
			return s.blobs.Delete(ctx, objectjob.Key(stageKind, in.LinkID))
		})
}
