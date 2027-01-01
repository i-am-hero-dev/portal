package page

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
)

// ErrFields refuses a list of field ids that cannot be a page's.
var ErrFields = errx.Validation("send 1 to 2000 valid field ids")

// pageFields is what one version of a page said its field ids are. The hub
// does not parse the page, so this report is the only way to know that a field
// answered earlier is gone.
type pageFields struct {
	TenantID string        `bson:"tenantID"`
	PageID   bson.ObjectID `bson:"pageID"`
	Version  int           `bson:"version"`
	Fields   []string      `bson:"fields"`
}

// AnswerSet is what is known of a page version's answers.
type AnswerSet struct {
	// Answers belong to fields of this version, also those given on an earlier one.
	Answers []*Answer
	// Orphaned are answers whose field this version does not have. They are
	// kept for the agent and never sent to the page.
	Orphaned []*Answer
	// FieldsKnown: the version reported its fields. Without it nothing is orphaned.
	FieldsKnown bool
}

func (s *Service) fieldColl() *mongo.Collection {
	return s.coll.Database().Collection("pageFields")
}

func (s *Service) ensureFieldIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.fieldColl(), []mongo.IndexModel{
		{Keys: bson.D{{Key: fieldPageID, Value: 1}, {Key: fieldVersion, Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "tenantID", Value: 1}}},
	}); err != nil {
		return fmt.Errorf("page field indexes: %w", err)
	}
	return nil
}

// ReportFields stores the field ids the open version of p says it has; a later
// report of the same version replaces it.
func (s *Service) ReportFields(ctx context.Context, p *Page, fields []string) error {
	if len(fields) == 0 || len(fields) > MaxFields || slices.ContainsFunc(fields, func(f string) bool { return !fieldRe.MatchString(f) }) {
		return ErrFields
	}
	key := mg.MustWithTenant(ctx, bson.D{{Key: fieldPageID, Value: p.ID}, {Key: fieldVersion, Value: p.Version}})
	doc := pageFields{TenantID: p.TenantID, PageID: p.ID, Version: p.Version, Fields: fields}
	if _, err := s.fieldColl().ReplaceOne(ctx, key, doc, replaceUpsert); err != nil {
		return fmt.Errorf("save page fields: %w", err)
	}
	// A delete that ran meanwhile has already cleaned up: leave nothing behind.
	if _, err := s.Get(ctx, p.ID.Hex()); errors.Is(err, ErrNotFound) {
		return errors.Join(err, s.dropFields(ctx, p.ID))
	}
	return nil
}

func (s *Service) dropFields(ctx context.Context, pageID bson.ObjectID) error {
	if _, err := s.fieldColl().DeleteMany(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldPageID, Value: pageID}})); err != nil {
		return fmt.Errorf("delete page fields: %w", err)
	}
	return nil
}

// reported returns the field ids p's version reported, nil when it did not.
func (s *Service) reported(ctx context.Context, p *Page) (map[string]bool, error) {
	var doc pageFields
	err := s.fieldColl().FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldPageID, Value: p.ID}, {Key: fieldVersion, Value: p.Version}})).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil //nolint:nilnil // a page without the report is a normal state
	}
	if err != nil {
		return nil, fmt.Errorf("read page fields: %w", err)
	}
	set := make(map[string]bool, len(doc.Fields))
	for _, f := range doc.Fields {
		set[f] = true
	}
	return set, nil
}

// AnswerSet sorts the answers of p's version, the ones carried from earlier
// versions included, into those the version shows and those it has no field for.
// An answer given on this very version is never orphaned: the page sent it, so
// the field is there.
func (s *Service) AnswerSet(ctx context.Context, p *Page) (*AnswerSet, error) {
	fields, err := s.reported(ctx, p)
	if err != nil {
		return nil, err
	}
	list, err := s.findAnswers(ctx, bson.D{{Key: fieldPageID, Value: p.ID}, {Key: fieldVersion, Value: p.Version}})
	if err != nil {
		return nil, err
	}
	out := &AnswerSet{Answers: []*Answer{}, Orphaned: []*Answer{}, FieldsKnown: fields != nil}
	for _, a := range list {
		switch {
		case a.From == 0, fields[a.FieldID], fields == nil && !a.Unseen:
			out.Answers = append(out.Answers, a)
		case fields != nil:
			out.Orphaned = append(out.Orphaned, a)
		}
	}
	return out, nil
}
