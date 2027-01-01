package page

import (
	"bytes"
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/mg"
)

// carryAnswers copies the answers of the old version to the new one. The hub
// does not parse the page, so a field counts as still there when its id appears
// in the new file as a quoted string ("line-01" in data-field="line-01", or in a
// script that builds the fields); the copy of any other is marked Unseen, until
// the page itself says which fields it has (AnswerSet).
// Every row is carried, also of a version that got more than MaxFields before
// the places were kept (answer_slot.go): each may be an acknowledged answer.
// Answers of the old version stay where they are, as its archive.
// The copies carry the replace's token (Write), so a replace that fails
// later removes only its own copies.
func (s *Service) carryAnswers(ctx context.Context, old *Page, version int, data []byte, token bson.ObjectID) error {
	cur, err := s.answerColl().Find(ctx,
		mg.MustWithTenant(ctx, bson.D{{Key: fieldPageID, Value: old.ID}, {Key: fieldVersion, Value: old.Version}}))
	if err != nil {
		return fmt.Errorf("read answers to carry: %w", err)
	}
	var list []*Answer
	if err = cur.All(ctx, &list); err != nil {
		return fmt.Errorf("decode answers to carry: %w", err)
	}
	var docs []any
	for i, a := range list {
		c := *a
		c.Slot = i + 1
		c.Version, c.Write, c.Unseen = version, token, !mentionsField(data, a.FieldID)
		if a.From == 0 {
			c.From = a.Version
		}
		docs = append(docs, c)
	}
	if len(docs) == 0 {
		return nil
	}
	if _, err := s.answerColl().InsertMany(ctx, docs); err != nil {
		return fmt.Errorf("carry answers to version %d: %w", version, err)
	}
	return nil
}

// dropAnswers removes the copies a replace wrote for a version that never
// became current, best effort and only those written by token. The version
// number was allotted to this replace alone (seal), so nothing else is there.
func (s *Service) dropAnswers(ctx context.Context, pageID bson.ObjectID, version int, token bson.ObjectID) {
	filter := bson.D{{Key: fieldPageID, Value: pageID}, {Key: fieldVersion, Value: version}, {Key: fieldWrite, Value: token}}
	_, _ = s.answerColl().DeleteMany(context.WithoutCancel(ctx), mg.MustWithTenant(ctx, filter)) //nolint:errcheck // unreachable copies are harmless
}

// mentionsField reports whether the field id appears in data in double or
// single quotes.
func mentionsField(data []byte, field string) bool {
	return bytes.Contains(data, []byte(`"`+field+`"`)) || bytes.Contains(data, []byte(`'`+field+`'`))
}
