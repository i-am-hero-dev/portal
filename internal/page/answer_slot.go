package page

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// The cap of MaxFields answers is kept by places: a new row takes the next
// free one of its page version, 1 to MaxFields, and a unique index gives each
// place once. So the insert that stores an answer is also what reserves its
// place: no row is ever stored past the cap and taken out again. The order of
// the row ids decides nothing, ids made in one second do not say which came first.
//
// A row leaves a version only with its page. So a place that was taken stays
// taken, and an edit, which changes the row of its field in place, needs none.
// Rows without a place, from before, count by their number. A version that had
// more than MaxFields of them keeps all: a replace numbers its copies on past
// MaxFields, and no new row finds a place there.
//
// This holds between hubs that keep places. A hub from before them, beside this one
// during a deploy or after a rollback, neither sees places nor keeps them, and can still
// drop an answer of a version near the cap. Accepted, no guard here: the check of the
// largest version before such a switch is in docs/dod/pages/replace-a-page-in-place.md.

// writeAnswer stores a: in the row of its field when there is one (changed is
// true), else in a new row at the next free place. ErrTooMuch when none is free.
func (s *Service) writeAnswer(ctx context.Context, a *Answer) (changed bool, err error) {
	// Every further round means that another save took the place or added the
	// field, and there are MaxFields places.
	for range MaxFields + 1 {
		changed, err = s.editAnswer(ctx, a)
		if err != nil || changed {
			return changed, err
		}
		a.Slot, err = s.nextSlot(ctx, a)
		if errors.Is(err, ErrTooMuch) {
			// The last place may have gone to another save of this very field
			// after the edit above looked for it: then this one is an edit.
			if changed, eerr := s.editAnswer(ctx, a); eerr != nil || changed {
				return changed, eerr
			}
		}
		if err != nil {
			return false, err
		}
		if s.beforeAnswerWrite != nil {
			s.beforeAnswerWrite()
		}
		_, err = s.answerColl().InsertOne(ctx, a)
		if err == nil {
			return false, nil
		}
		if !mongo.IsDuplicateKeyError(err) {
			return false, fmt.Errorf("save new answer: %w", err)
		}
	}
	return false, ErrTooMuch
}

// editAnswer writes a over the row of its field, which keeps its place. false
// when the field has no row yet.
func (s *Service) editAnswer(ctx context.Context, a *Answer) (bool, error) {
	res, err := s.answerColl().UpdateOne(ctx, a.key(), bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "tenantID", Value: a.TenantID}, {Key: "taskID", Value: a.TaskID}, {Key: "value", Value: a.Value},
			{Key: "by", Value: a.By}, {Key: "via", Value: a.Via}, {Key: "at", Value: a.At}, {Key: fieldWrite, Value: a.Write},
		}},
		// It is an answer of this version now, no copy of an earlier one.
		{Key: "$unset", Value: bson.D{{Key: "from", Value: ""}, {Key: "unseen", Value: ""}}},
	})
	if err != nil {
		return false, fmt.Errorf("save answer: %w", err)
	}
	return res.MatchedCount == 1, nil
}

// nextSlot is the next free place in the version of a. The number of rows and
// the highest place both count: rows from before have no place.
func (s *Service) nextSlot(ctx context.Context, a *Answer) (int, error) {
	version := bson.D{{Key: fieldPageID, Value: a.PageID}, {Key: fieldVersion, Value: a.Version}}
	rows, err := s.answerColl().CountDocuments(ctx, version)
	if err != nil {
		return 0, fmt.Errorf("count answers: %w", err)
	}
	var last struct {
		Slot int `bson:"slot"`
	}
	err = s.answerColl().FindOne(ctx, append(version, bson.E{Key: fieldSlot, Value: bson.D{{Key: "$exists", Value: true}}}),
		options.FindOne().SetSort(bson.D{{Key: fieldSlot, Value: -1}}).SetProjection(bson.D{{Key: fieldSlot, Value: 1}})).Decode(&last)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return 0, fmt.Errorf("read the last place of the answers: %w", err)
	}
	slot := max(int(rows), last.Slot) + 1
	if slot > MaxFields {
		return 0, ErrTooMuch
	}
	return slot, nil
}

// key is the filter of the one row that a field has in a page version.
func (a *Answer) key() bson.D {
	return bson.D{{Key: fieldPageID, Value: a.PageID}, {Key: fieldVersion, Value: a.Version}, {Key: "fieldID", Value: a.FieldID}}
}
