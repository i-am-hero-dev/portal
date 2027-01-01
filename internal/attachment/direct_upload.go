package attachment

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/objectjob"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const directLease = 2 * time.Minute

type directUpload struct {
	Key      string    `bson:"key"`
	Name     string    `bson:"name"`
	Size     int       `bson:"size"`
	Deadline time.Time `bson:"deadline"`
	State    string    `bson:"state"`
	Error    string    `bson:"error,omitempty"`
}

type DirectInput = objectjob.StagedInput

type directBlobs interface {
	UploadURL(context.Context, string, int, time.Duration) (string, error)
	ObjectSize(context.Context, string) (int64, error)
}

type DirectPreparation struct {
	URL       string    `json:"put_url"`
	ExpiresAt time.Time `json:"expires_at"`
}

type DirectStatus struct {
	State string     `json:"state"`
	Error string     `json:"error,omitempty"`
	File  *uploadOut `json:"file,omitempty"`
}

func (s *Service) WithDirectUploads(d objectjob.StagedUploads) *Service { s.direct = d; return s }

func (s *Service) SupportsDirectUploads() bool {
	if s == nil { // no attachment service: a caller behind an interface asks all the same
		return false
	}
	_, ok := s.blobs.(directBlobs)
	return ok && s.direct != nil
}

func directKey(id bson.ObjectID) string { return objectjob.Key("attachments", id) }

func linkInput(l *uploadLink) DirectInput {
	return DirectInput{TenantID: l.TenantID, LinkID: l.ID, Deadline: l.Direct.Deadline}
}

func liveLink(token string, now time.Time) bson.D {
	return bson.D{{Key: "hash", Value: hashToken(token)}, {Key: "expiresAt", Value: bson.D{{Key: "$gt", Value: now}}}}
}

func (s *Service) findDirectLink(ctx context.Context, token string) (*uploadLink, error) {
	var l uploadLink
	err := s.links().FindOne(ctx, liveLink(token, utc.Now())).Decode(&l)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrLinkInvalid
	}
	if err != nil {
		return nil, fmt.Errorf("find upload link: %w", err)
	}
	return &l, nil
}

// PrepareDirect reserves the existing one-time link and creates a constrained
// PUT URL. Callers upload bytes themselves, then signal completion.
func (s *Service) PrepareDirect(ctx context.Context, token, name string, size int) (DirectPreparation, error) {
	blobs, ok := s.blobs.(directBlobs)
	if !ok || s.direct == nil {
		return DirectPreparation{}, errx.Conflict("direct uploads are unavailable")
	}
	if size <= 0 || size > MaxSize {
		return DirectPreparation{}, ErrTooBig
	}
	l, err := s.findDirectLink(ctx, token)
	if err != nil {
		return DirectPreparation{}, err
	}
	safeName := cleanName(name, "")
	if l.Direct == nil {
		now := utc.Now()
		d := directUpload{Key: directKey(l.ID), Name: safeName, Size: size, Deadline: minTime(now.Add(directLease), l.ExpiresAt), State: "pending"}
		// A run's file may replace an earlier one, whose size then counts as
		// free: only the waiter knows that, and it checks the plan.
		if l.Run == nil {
			if planErr := s.checkPlan(tenant.Set(ctx, l.TenantID), size); planErr != nil {
				return DirectPreparation{}, planErr
			}
		}
		keep := 10 * time.Minute
		if l.Held {
			keep = heldFor
		}
		filter := append(liveLink(token, now), bson.E{Key: "direct", Value: bson.D{{Key: "$exists", Value: false}}})
		update := bson.D{{Key: "$set", Value: bson.D{{Key: "direct", Value: d}, {Key: "expiresAt", Value: d.Deadline.Add(keep)}}}}
		err = s.links().FindOneAndUpdate(ctx, filter, update, options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(l)
		if errors.Is(err, mongo.ErrNoDocuments) {
			l, err = s.findDirectLink(ctx, token)
		}
		if err != nil {
			return DirectPreparation{}, err
		}
	}
	if l.Direct == nil || l.Direct.State != "pending" || l.Direct.Name != safeName || l.Direct.Size != size {
		return DirectPreparation{}, ErrLinkInvalid
	}
	ttl := l.Direct.Deadline.Sub(utc.Now()).Truncate(time.Second)
	if ttl < time.Second {
		return DirectPreparation{}, ErrLinkInvalid
	}
	url, err := blobs.UploadURL(ctx, l.Direct.Key, size, ttl)
	if err != nil {
		return DirectPreparation{}, err
	}
	if err := s.direct.Start(ctx, linkInput(l)); err != nil {
		return DirectPreparation{}, fmt.Errorf("start upload verification: %w", err)
	}
	return DirectPreparation{URL: url, ExpiresAt: l.Direct.Deadline}, nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (s *Service) DirectStatus(ctx context.Context, token string, complete bool) (DirectStatus, error) {
	l, err := s.findDirectLink(ctx, token)
	if err != nil {
		return DirectStatus{}, err
	}
	if l.Direct == nil {
		return DirectStatus{}, ErrLinkInvalid
	}
	if complete && l.Direct.State == "pending" {
		if !l.Direct.Deadline.After(utc.Now()) {
			return DirectStatus{}, ErrLinkInvalid
		}
		if s.direct == nil {
			return DirectStatus{}, errx.Conflict("direct uploads are unavailable")
		}
		if err := s.direct.Complete(ctx, linkInput(l)); err != nil {
			return DirectStatus{}, fmt.Errorf("complete direct upload: %w", err)
		}
	}
	out := DirectStatus{State: l.Direct.State, Error: l.Direct.Error}
	if l.Direct.State == "ready" {
		a, err := s.meta(tenant.Set(ctx, l.TenantID), l.ID)
		if l.Run != nil && errors.Is(err, ErrNotFound) {
			return out, nil // stored, and a later file of the run's name took its place
		}
		if err != nil {
			return DirectStatus{}, err
		}
		out.File = &uploadOut{ID: a.ID.Hex(), Name: a.Name, Size: a.Size, ContentType: a.ContentType}
	}
	return out, nil
}

// verifyDirect runs only on the waiter.
func (s *Service) verifyDirect(ctx context.Context, in DirectInput) error {
	ctx = tenant.Set(ctx, in.TenantID)
	l, err := s.directLink(ctx, in)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil
	}
	if err != nil {
		return err
	}
	if l.Direct.State != "pending" && l.Direct.State != "ready" {
		return nil
	}
	v := directVersion(l)
	if a, getErr := s.Get(ctx, l.ID.Hex()); getErr == nil {
		return s.readyDirect(ctx, in, a, v)
	} else if !errors.Is(getErr, ErrNotFound) {
		return getErr
	}
	if l.Direct.State == "ready" {
		return nil // a later file took its place
	}
	blobs, ok := s.blobs.(directBlobs)
	if !ok {
		return errx.Conflict("direct uploads are unavailable")
	}
	size, err := blobs.ObjectSize(ctx, directKey(in.LinkID))
	if err != nil {
		return err
	}
	if size != int64(l.Direct.Size) || size > MaxSize {
		return s.finishDirect(ctx, in, "failed", ErrTooBig.Error())
	}
	data, err := s.blobs.Get(ctx, directKey(in.LinkID))
	if err != nil {
		return err
	}
	if len(data) != l.Direct.Size {
		return s.finishDirect(ctx, in, "failed", "uploaded size changed")
	}
	if l.Held { // first, so that no held file stays without an end
		if err = s.expireHeld(ctx, in); err != nil {
			return fmt.Errorf("schedule the end of a held file: %w", err)
		}
	}
	ctx = actor.Set(ctx, l.Actor)
	var a *Attachment
	save := func(name string) (_ string, saveErr error) {
		a, saveErr = s.saveDirect(ctx, l, name, data, v)
		if saveErr != nil {
			return "", saveErr
		}
		return a.Name, nil
	}
	if l.Run != nil {
		if s.publishRun == nil {
			return errx.Conflict("run upload verification is unavailable")
		}
		err = s.publishRun(ctx, *l.Run, l.TaskID, l.Direct.Name, data, save)
	} else {
		_, err = save(l.Direct.Name)
	}
	if err != nil {
		code := errx.HTTPStatus(err)
		if code >= 400 && code < 500 {
			return s.finishDirect(ctx, in, "failed", err.Error())
		}
		return err
	}
	return s.readyDirect(ctx, in, a, v)
}
