package page

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Limits of the answers. The hub does not parse the page's HTML, so it cannot
// know which field ids are "real": it enforces only the shape of an id, the
// size of a value and the number of fields, so a page cannot fill the database.
const (
	MaxValueBytes = 4096
	MaxFields     = 2000
)

// fieldRe is the shape of a field id: "line-01", "shot-0312", "q.3:a".
var fieldRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,63}$`)

// ViaPage marks an answer that came through the page bridge.
const ViaPage = "page"

// Answer errors; messages are shown in the task page's "not saved" status.
var (
	ErrField    = errx.Validation("the field id must be 1 to 64 characters: letters, digits and _ . : - (not starting with a symbol)")
	ErrValue    = errx.Validation("the value must be UTF-8 text of at most 4096 bytes")
	ErrTooMuch  = errx.Validation("a page can hold at most 2000 answers, those carried from its earlier versions included; publish the rest as a new page")
	ErrNotYours = errx.NotFound("page not found on this task")
)

// Answer is the owner's value of one field of a page, last write wins. No
// history of overwritten values is kept in v1.
type Answer struct {
	TenantID string        `bson:"tenantID"`
	TaskID   bson.ObjectID `bson:"taskID"`
	PageID   bson.ObjectID `bson:"pageID"`
	// Version is the page version this row belongs to. From is set on a row
	// a replace copied: the version the answer was really given on.
	Version int `bson:"version"`
	From    int `bson:"from,omitempty"`
	// Unseen marks such a copy when the new file does not name the field.
	Unseen  bool        `bson:"unseen,omitempty"`
	FieldID string      `bson:"fieldID"`
	Value   string      `bson:"value"`
	By      actor.Actor `bson:"by"`
	// Via says how the value arrived: always ViaPage in v1. The hub cannot tell
	// a keystroke of the owner from a message the agent's own script posted, so
	// whoever reads answers must treat them as input from the page.
	Via string    `bson:"via"`
	At  time.Time `bson:"at"`
	// Slot is the place of the row in its version (answer_slot.go). A row from
	// before the places were kept has none.
	Slot int `bson:"slot,omitempty"`
	// Write identifies the save (or the replace's copy) that wrote this
	// row, so a save that is refused or a replace that lost can remove its
	// own row and never one another save or replace wrote since.
	Write bson.ObjectID `bson:"write,omitempty"`
}

func (s *Service) answerColl() *mongo.Collection {
	return s.coll.Database().Collection("pageAnswers")
}

func (s *Service) ensureAnswerIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.answerColl(), []mongo.IndexModel{
		{Keys: bson.D{{Key: fieldPageID, Value: 1}, {Key: fieldVersion, Value: 1}, {Key: "fieldID", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: fieldPageID, Value: 1}, {Key: fieldVersion, Value: 1}, {Key: fieldSlot, Value: 1}}, Options: options.Index().SetUnique(true).
			SetPartialFilterExpression(bson.D{{Key: fieldSlot, Value: bson.D{{Key: "$exists", Value: true}}}})},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}}},
	}); err != nil {
		return fmt.Errorf("page answer indexes: %w", err)
	}
	return nil
}

// checkAnswer validates one field and value.
func checkAnswer(field, value string) error {
	if !fieldRe.MatchString(field) {
		return ErrField
	}
	if len(value) > MaxValueBytes || !utf8.ValidString(value) {
		return ErrValue
	}
	return nil
}

// SaveAnswer stores the value of one field of p (upsert, last write wins). The
// caller has checked that the page belongs to the task the owner may see; the
// actor is the owner's session. A page replaced, being replaced or deleted
// since p was read is refused, before or after the write (answer_guard.go).
func (s *Service) SaveAnswer(ctx context.Context, p *Page, field, value string) error {
	if err := checkAnswer(field, value); err != nil {
		return err
	}
	tid := tenant.MustGet(ctx)
	if tid != p.TenantID {
		return ErrNotFound
	}
	if err := s.checkPage(ctx, p); err != nil {
		return err
	}
	doc := Answer{
		TenantID: tid, TaskID: p.TaskID, PageID: p.ID, Version: p.Version, FieldID: field, Value: value,
		By: actor.FromContext(ctx, tid), Via: ViaPage, At: utc.Now(), Write: bson.NewObjectID(),
	}
	changed, err := s.writeAnswer(ctx, &doc)
	if err != nil {
		return err
	}
	if s.beforeAnswerCheck != nil {
		s.beforeAnswerCheck()
	}
	// Acknowledged only if the page did not move meanwhile (answer_guard.go).
	if err := s.checkPage(ctx, p); err != nil {
		if errors.Is(err, ErrNotFound) {
			// The delete may have removed the answers before this row was
			// written: take it out, a deleted page keeps no answers.
			s.dropOwnWrite(ctx, &doc)
		}
		return err
	}
	s.auditAnswer(ctx, p, field, value, changed)
	return nil
}

// seen leaves out the copies of answers whose field the file does not name.
var seen = bson.E{Key: "unseen", Value: bson.D{{Key: "$ne", Value: true}}}

// Answers returns the answers of p's version, oldest first, without those whose
// field its file does not name; AnswerSet knows better once the page reported.
func (s *Service) Answers(ctx context.Context, p *Page) ([]*Answer, error) {
	return s.findAnswers(ctx, bson.D{{Key: fieldPageID, Value: p.ID}, {Key: fieldVersion, Value: p.Version}, seen})
}

func (s *Service) findAnswers(ctx context.Context, filter bson.D) ([]*Answer, error) {
	cur, err := s.answerColl().Find(ctx, mg.MustWithTenant(ctx, filter), options.Find().SetSort(bson.D{{Key: "at", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("list answers: %w", err)
	}
	out := []*Answer{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode answers: %w", err)
	}
	return out, nil
}

// CountAnswers is the number of answers of the current version of p.
func (s *Service) CountAnswers(ctx context.Context, p *Page) (int, error) {
	n, err := s.answerColl().CountDocuments(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldPageID, Value: p.ID}, {Key: fieldVersion, Value: p.Version}, seen}))
	if err != nil {
		return 0, fmt.Errorf("count answers: %w", err)
	}
	return int(n), nil
}
