package page

import (
	"context"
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
	ErrTooMuch  = errx.Validation("a page can hold at most 2000 answers")
	ErrNotYours = errx.NotFound("page not found on this task")
)

// Answer is the owner's value of one field of a page, last write wins. No
// history of overwritten values is kept in v1.
type Answer struct {
	TenantID string        `bson:"tenantID"`
	TaskID   bson.ObjectID `bson:"taskID"`
	PageID   bson.ObjectID `bson:"pageID"`
	// Version is the page version the answer was given on (always 1 in v1);
	// a later re-upload keeps answers by field id.
	Version int         `bson:"version"`
	FieldID string      `bson:"fieldID"`
	Value   string      `bson:"value"`
	By      actor.Actor `bson:"by"`
	// Via says how the value arrived: always ViaPage in v1. The hub cannot tell
	// a keystroke of the owner from a message the agent's own script posted, so
	// whoever reads answers must treat them as input from the page.
	Via string    `bson:"via"`
	At  time.Time `bson:"at"`
}

func (s *Service) answerColl() *mongo.Collection {
	return s.coll.Database().Collection("pageAnswers")
}

func (s *Service) ensureAnswerIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.answerColl(), []mongo.IndexModel{
		{Keys: bson.D{{Key: "pageID", Value: 1}, {Key: "version", Value: 1}, {Key: "fieldID", Value: 1}}, Options: options.Index().SetUnique(true)},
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
// actor is the owner's session.
func (s *Service) SaveAnswer(ctx context.Context, p *Page, field, value string) error {
	if err := checkAnswer(field, value); err != nil {
		return err
	}
	tid := tenant.MustGet(ctx)
	if tid != p.TenantID {
		return ErrNotFound
	}
	key := bson.D{{Key: "pageID", Value: p.ID}, {Key: "version", Value: p.Version}, {Key: "fieldID", Value: field}}
	// A new field counts against the cap; rewriting an existing one never does.
	exists, err := s.answerColl().CountDocuments(ctx, key)
	if err != nil {
		return fmt.Errorf("check answer: %w", err)
	}
	if exists == 0 {
		n, cerr := s.answerColl().CountDocuments(ctx, bson.D{{Key: "pageID", Value: p.ID}, {Key: "version", Value: p.Version}})
		if cerr != nil {
			return fmt.Errorf("count answers: %w", cerr)
		}
		if n >= MaxFields {
			return ErrTooMuch
		}
	}
	doc := Answer{TenantID: tid, TaskID: p.TaskID, PageID: p.ID, Version: p.Version, FieldID: field, Value: value,
		By: actor.FromContext(ctx, tid), Via: ViaPage, At: utc.Now()}
	if _, err := s.answerColl().ReplaceOne(ctx, key, doc, replaceUpsert); err != nil {
		return fmt.Errorf("save answer: %w", err)
	}
	s.auditAnswer(ctx, p, field, value, exists > 0)
	return nil
}

// Answers returns every answer of the current version of p, oldest field first.
func (s *Service) Answers(ctx context.Context, p *Page) ([]*Answer, error) {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "pageID", Value: p.ID}, {Key: "version", Value: p.Version}})
	cur, err := s.answerColl().Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "at", Value: 1}}))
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
	n, err := s.answerColl().CountDocuments(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "pageID", Value: p.ID}, {Key: "version", Value: p.Version}}))
	if err != nil {
		return 0, fmt.Errorf("count answers: %w", err)
	}
	return int(n), nil
}
