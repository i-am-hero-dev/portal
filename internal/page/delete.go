package page

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
)

// Delete unpublishes a page of the current tenant with its answers. Under the
// publishing lock, which answer saves also take, so no save can add an
// answer after the delete. The answers go first: if removing them fails the
// page stays and the call can be repeated. A failed object delete only
// leaves an orphan.
func (s *Service) Delete(ctx context.Context, id string) (*Page, error) {
	p, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	// The record goes first and only at the version just read: a replace
	// that switched meanwhile stored other bytes, so read again and remove
	// those. Once the record is gone the page cannot be opened and no save
	// is acknowledged (answer_guard.go), so a failure later never leaves a
	// page that opens without its answers.
	if p, err = s.deleteRecord(ctx, p); err != nil {
		return nil, err
	}
	if _, err := s.answerColl().DeleteMany(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldPageID, Value: p.ID}})); err != nil {
		// Answers of a page that no longer exists are never shown or counted.
		logctx.L(ctx, s.log).Warn("delete answers of a deleted page", zap.String("page", p.ID.Hex()), zap.Error(err))
	}
	if err := s.dropFields(ctx, p.ID); err != nil {
		logctx.L(ctx, s.log).Warn("delete field list of a deleted page", zap.String("page", p.ID.Hex()), zap.Error(err))
	}
	// The record is gone, so the page is unreachable either way.
	s.dropAllBytes(ctx, p)
	s.tell(p.TenantID, p.TaskID)
	return p, nil
}

// deleteRecordTries bounds the retries of a delete racing replaces.
const deleteRecordTries = 5

// deleteRecord removes the record of p if it is still at the version read,
// and returns the record it removed (its StorageKey names the bytes).
func (s *Service) deleteRecord(ctx context.Context, p *Page) (*Page, error) {
	for range deleteRecordTries {
		res, err := s.coll.DeleteOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: p.ID}, {Key: fieldVersion, Value: p.Version}}))
		if err != nil {
			return nil, fmt.Errorf("delete page: %w", err)
		}
		if res.DeletedCount == 1 {
			return p, nil
		}
		if p, err = s.findOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: p.ID}})); err != nil {
			return nil, err // gone: deleted by someone else
		}
	}
	return nil, ErrReplaceRace
}
