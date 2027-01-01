package page

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// Answers, replaces and deletes without a cross-collection transaction (the
// database is a single server, no transactions). The page record is the one
// place every party writes or reads atomically:
//
//   - a replace first seals the record (sealedAt, set only if the version is
//     still the one it read), then copies the answers, then switches the
//     version and removes the seal in one update;
//   - a delete removes the record only if its version is still the one it
//     read, then the answers;
//   - a save writes its answer, then reads the record again, and is
//     acknowledged only if the record is still there, at the same version,
//     and not sealed.
//
// If the second read saw no seal, any later seal (and so the copy) comes
// after the write, so the copy holds it. Otherwise the save answers 409 and
// nothing is undone: the value may or may not have been carried, and the
// owner reloads and sees which. So an acknowledged answer is never lost, and
// no rollback can erase a newer answer.

// ErrPageReplaced answers a save made on a version that is no longer the
// page's, or while a replace was carrying the answers over.
var ErrPageReplaced = errx.Conflict("this page was replaced while it was open; reload it and answer again")

// staleSeal: a seal older than this was left by a replace that crashed
// between sealing and switching; saves then ignore it. A replace holds it
// for a few database calls.
const staleSeal = 10 * time.Minute

// checkPage reads p again and says whether an answer on p.Version may be
// written (before the write) or acknowledged (after it).
//
// A stale seal is broken first (removed by its token), so the replace that
// left it can no longer switch the page: a save acknowledged after that is
// never left out of a version published later.
func (s *Service) checkPage(ctx context.Context, p *Page) error {
	for range 2 {
		cur, err := s.findOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: p.ID}}))
		switch {
		case errors.Is(err, ErrNotFound):
			return ErrNotFound
		case err != nil:
			return fmt.Errorf("check page of answer: %w", err)
		case cur.Version != p.Version:
			return ErrPageReplaced
		case cur.SealedAt == nil:
			return nil
		case utc.Now().Sub(*cur.SealedAt) < staleSeal:
			return ErrPageReplaced
		}
		if err := s.breakSeal(ctx, cur); err != nil {
			return err
		}
	}
	return ErrPageReplaced
}

// breakSeal removes a stale seal, only the one cur saw (same token).
func (s *Service) breakSeal(ctx context.Context, cur *Page) error {
	_, err := s.coll.UpdateOne(ctx,
		mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: cur.ID}, {Key: fieldSealToken, Value: cur.SealToken}}),
		bson.D{{Key: "$unset", Value: bson.D{{Key: fieldSealedAt, Value: ""}, {Key: fieldSealToken, Value: ""}}}})
	if err != nil {
		return fmt.Errorf("break stale seal: %w", err)
	}
	return nil
}

// seal marks the record of old as being replaced by the replace token,
// only if it is still at old.Version and no other replace holds a fresh
// seal, and allots the version number this replace will publish: one more
// than any number allotted before (versionSeq), so two replaces never
// prepare answers under the same number, not even one whose seal went stale
// and that resumes after another replace published. ok is false when
// another replace or a delete got there first.
func (s *Service) seal(ctx context.Context, old *Page, token bson.ObjectID) (version int, ok bool, err error) {
	now := utc.Now()
	free := bson.A{
		bson.D{{Key: fieldSealedAt, Value: bson.D{{Key: "$exists", Value: false}}}},
		bson.D{{Key: fieldSealedAt, Value: bson.D{{Key: "$lt", Value: now.Add(-staleSeal)}}}},
	}
	next := bson.D{{Key: "$add", Value: bson.A{
		bson.D{{Key: "$max", Value: bson.A{bson.D{{Key: "$ifNull", Value: bson.A{"$" + fieldVersionSeq, "$" + fieldVersion}}}, "$" + fieldVersion}}}, 1,
	}}}
	update := bson.A{bson.D{{Key: "$set", Value: bson.D{
		{Key: fieldVersionSeq, Value: next}, {Key: fieldSealedAt, Value: now}, {Key: fieldSealToken, Value: token},
	}}}}
	var got struct {
		Seq int `bson:"versionSeq"`
	}
	err = s.coll.FindOneAndUpdate(ctx,
		mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: old.ID}, {Key: fieldVersion, Value: old.Version}, {Key: "$or", Value: free}}),
		update, options.FindOneAndUpdate().SetReturnDocument(options.After).SetProjection(bson.D{{Key: fieldVersionSeq, Value: 1}})).Decode(&got)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("seal page for replace: %w", err)
	}
	return got.Seq, true, nil
}

// unseal removes this replace's seal after it did not switch.
func (s *Service) unseal(ctx context.Context, old *Page, token bson.ObjectID) {
	uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err := s.coll.UpdateOne(uctx,
		mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: old.ID}, {Key: fieldSealToken, Value: token}}),
		bson.D{{Key: "$unset", Value: bson.D{{Key: fieldSealedAt, Value: ""}, {Key: fieldSealToken, Value: ""}}}})
	if err != nil {
		// Saves ignore a seal after staleSeal; until then they answer 409.
		logctx.L(ctx, s.log).Warn("unseal page after failed replace", zap.String("page", old.ID.Hex()), zap.Error(err))
	}
}

// dropOwnWrite removes the row a if this save wrote it last (a later save or
// a replace's copy has another write token). Used when the save is not
// acknowledged because the page is gone.
func (s *Service) dropOwnWrite(ctx context.Context, a *Answer) {
	uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := s.answerColl().DeleteOne(uctx, append(a.key(), bson.E{Key: fieldWrite, Value: a.Write})); err != nil {
		// A row of a deleted page is never shown or counted.
		logctx.L(ctx, s.log).Warn("remove refused answer", zap.Error(err))
	}
}
