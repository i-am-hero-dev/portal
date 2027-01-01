package page

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
)

// ErrLeaseLost is returned when the publishing lock ran out under a slow
// upload; the page was not stored and the caller may simply try again.
var ErrLeaseLost = errx.Conflict("the upload took too long and was not stored; try again")

// commit checks the caps and inserts the record of p, under the account's
// lock. The object of p is already stored. Whatever refuses the upload, the
// caller deletes the object.
func (s *Service) commit(ctx context.Context, p *Page, capFilter bson.D, limit int, errFull error) error {
	token, unlock, err := s.lock(ctx, p.TenantID)
	if err != nil {
		return err
	}
	defer unlock()
	n, err := s.coll.CountDocuments(ctx, mg.MustWithTenant(ctx, capFilter))
	if err != nil {
		return fmt.Errorf("count pages: %w", err)
	}
	if n >= int64(limit) {
		return errFull
	}
	if err = s.checkPlan(ctx, int64(p.Size)); err != nil {
		return err
	}
	if err = s.insertRecord(ctx, p); err != nil {
		// A timeout or a dropped connection does not say whether the write
		// landed, and a lookup now could race an insert still in flight. So
		// after any insert error the object is kept: a stored record with
		// its bytes is safe, an orphaned object only costs storage.
		return &recordKeptError{err: fmt.Errorf("insert page: %w", err)}
	}
	if s.beforeFence != nil {
		s.beforeFence()
	}
	// Fence: if the lease ran out while the checks ran, another upload may
	// have counted without this page. Take the record back out.
	ok, err := s.holds(ctx, p.TenantID, token)
	if err == nil && ok {
		return nil
	}
	if derr := s.removeRecord(context.WithoutCancel(ctx), p.ID); derr != nil {
		return &recordKeptError{err: derr}
	}
	if err != nil {
		return err
	}
	return ErrLeaseLost
}

// recordKeptError: the record's insert failed, or its removal after a lost
// lock did, so the record may exist. The caller must then keep the object.
type recordKeptError struct{ err error }

func (e *recordKeptError) Error() string { return "remove page after lost lock: " + e.err.Error() }
func (e *recordKeptError) Unwrap() error { return e.err }

func (s *Service) insertRecord(ctx context.Context, p *Page) error {
	if s.insert != nil {
		return s.insert(ctx, p)
	}
	_, err := s.coll.InsertOne(ctx, p)
	return err //nolint:wrapcheck // the caller wraps it with the page id
}

func (s *Service) removeRecord(ctx context.Context, id bson.ObjectID) error {
	if s.dropRecord != nil {
		return s.dropRecord(ctx, id)
	}
	if _, err := s.coll.DeleteOne(ctx, bson.D{{Key: "_id", Value: id}}); err != nil {
		return fmt.Errorf("delete record: %w", err)
	}
	return nil
}
