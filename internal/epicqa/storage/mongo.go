// Package storage keeps the QA rounds of epics in MongoDB.
package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/epicqa"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

var _ epicqa.Storage = (*Store)(nil)

// Store keeps the rounds in "epic_qa_rounds".
type Store struct{ col *mongo.Collection }

// New creates the store.
func New(ses *mg.Session) *Store { return &Store{col: ses.Collection("epic_qa_rounds")} }

// EnsureIndexes: a number is given once in an epic, one round walks at a time, and a run
// walks one round.
func (s *Store) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.col, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "epicID", Value: 1}, {Key: "number", Value: -1}}, Options: options.Index().SetUnique(true)},
		{
			Keys:    bson.D{{Key: "epicID", Value: 1}},
			Options: options.Index().SetName("one_walking").SetUnique(true).SetPartialFilterExpression(bson.D{{Key: "state", Value: model.StateWalking}}),
		},
		{Keys: bson.D{{Key: "runID", Value: 1}}, Options: options.Index().SetUnique(true)},
		{ // the rounds that wait for their filing, of every tenant
			Keys:    bson.D{{Key: "endedAt", Value: 1}},
			Options: options.Index().SetName("filing_waiting").SetPartialFilterExpression(bson.D{{Key: "filings.state", Value: model.FilingPending}}),
		},
		{ // and those that still owe what follows a reopen
			Keys:    bson.D{{Key: "filingTriedAt", Value: 1}},
			Options: options.Index().SetName("filing_owed").SetPartialFilterExpression(bson.D{{Key: "filings.owed", Value: true}}),
		},
		{ // and those that still owe the mark on their epic
			Keys:    bson.D{{Key: "markOwed", Value: 1}},
			Options: options.Index().SetName("mark_owed").SetPartialFilterExpression(bson.D{{Key: "markOwed", Value: true}}),
		},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "epicID", Value: 1}, {Key: "filings.state", Value: 1}}},
	})
	if err != nil {
		return fmt.Errorf("ensure indexes of the QA rounds: %w", err)
	}
	return nil
}

func scoped(ctx context.Context, f bson.D) (bson.D, error) {
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	return mg.WithTenant(ctx, f), nil
}

// Add implements epicqa.Storage.
func (s *Store) Add(ctx context.Context, r *model.Round) error {
	if r.TenantID == "" || r.TenantID != tenant.Get(ctx) {
		return errx.Unauthorized("the round is of another tenant")
	}
	_, err := s.col.InsertOne(ctx, r)
	if mongo.IsDuplicateKeyError(err) {
		return epicqa.ErrTaken
	}
	if err != nil {
		return fmt.Errorf("store a QA round: %w", err)
	}
	return nil
}

// Latest implements epicqa.Storage.
func (s *Store) Latest(ctx context.Context, epicID bson.ObjectID, checked bool) (*model.Round, error) {
	f := bson.D{{Key: "epicID", Value: epicID}}
	if checked {
		f = append(f, bson.E{Key: "state", Value: bson.D{{Key: "$in", Value: bson.A{model.StatePassed, model.StateFound}}}})
	}
	return s.one(ctx, f)
}

// ByRun implements epicqa.Storage.
func (s *Store) ByRun(ctx context.Context, runID bson.ObjectID) (*model.Round, error) {
	return s.one(ctx, bson.D{{Key: "runID", Value: runID}})
}

func (s *Store) one(ctx context.Context, f bson.D) (*model.Round, error) {
	f, err := scoped(ctx, f)
	if err != nil {
		return nil, err
	}
	var r model.Round
	err = s.col.FindOne(ctx, f, options.FindOne().SetSort(bson.D{{Key: "number", Value: -1}})).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, epicqa.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load a QA round: %w", err)
	}
	return &r, nil
}

// End implements epicqa.Storage.
func (s *Store) End(ctx context.Context, id bson.ObjectID, e *model.End, at time.Time) (bool, error) {
	f, err := scoped(ctx, bson.D{{Key: "_id", Value: id}, {Key: "state", Value: model.StateWalking}})
	if err != nil {
		return false, err
	}
	res, err := s.col.UpdateOne(ctx, f, bson.D{{Key: "$set", Value: bson.D{
		{Key: "state", Value: e.State}, {Key: "reason", Value: e.Reason}, {Key: "posted", Value: e.Posted}, {Key: "built", Value: e.Built}, {Key: "walked", Value: e.Walked}, {Key: "findings", Value: e.Findings}, {Key: "rechecks", Value: e.Rechecks}, {Key: "endedAt", Value: at},
		{Key: "filings", Value: e.Filings()}, // in this update: no finding is accepted and not recorded
		{Key: "markOwed", Value: e.State == model.StateFound},
	}}})
	if err != nil {
		return false, fmt.Errorf("end a QA round: %w", err)
	}
	return res.MatchedCount == 1, nil
}
