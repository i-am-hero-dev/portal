package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/mg"
)

// ensureReads: one record per commit, and those that a day paid for.
func (s *Mongo) ensureReads(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.reads, []mongo.IndexModel{
		{Keys: bson.D{{Key: fieldTenant, Value: 1}, {Key: fieldProject, Value: 1}, {Key: fieldRepo, Value: 1}, {Key: fieldSHA, Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: fieldTenant, Value: 1}, {Key: fieldProject, Value: 1}, {Key: fieldCallsAt, Value: 1}}},
	}); err != nil {
		return fmt.Errorf("security read indexes: %w", err)
	}
	return nil
}

// MoveRead implements secscan.Reads.
func (s *Mongo) MoveRead(ctx context.Context, projectID bson.ObjectID, offs, readOffs int, repo, from, to string) error {
	on := append(isOn(offs), bson.E{Key: fieldModels, Value: true}, bson.E{Key: fieldReadOffs, Value: readOffs})
	return s.move(ctx, projectID, on, fieldReadRepos, (*model.Scan).ReadCheckpoint, repo, from, to)
}

// PassRead implements secscan.Reads.
func (s *Mongo) PassRead(ctx context.Context, projectID bson.ObjectID, repo, from, to string) error {
	return s.pass(ctx, projectID, fieldReadRepos, "last.read.problems", repo, from, to)
}

func ofCommit(ctx context.Context, projectID bson.ObjectID, repo, sha string, more ...bson.E) bson.D {
	return ofProject(ctx, projectID, append([]bson.E{{Key: fieldRepo, Value: repo}, {Key: fieldSHA, Value: sha}}, more...)...)
}

// ReadOf implements secscan.Reads.
func (s *Mongo) ReadOf(ctx context.Context, projectID bson.ObjectID, repo, sha string) (*model.Read, error) {
	out := model.Read{ProjectID: projectID, Repo: repo, SHA: sha}
	if err := s.reads.FindOne(ctx, ofCommit(ctx, projectID, repo, sha)).Decode(&out); err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return nil, fmt.Errorf("find what a model read: %w", err)
	}
	return &out, nil
}

// ReadInFull implements secscan.Reads.
func (s *Mongo) ReadInFull(ctx context.Context, projectID bson.ObjectID, repo string, shas []string) (map[string]bool, error) {
	out := make(map[string]bool, len(shas))
	if len(shas) == 0 {
		return out, nil
	}
	cur, err := s.reads.Find(ctx, ofProject(ctx, projectID, bson.E{Key: fieldRepo, Value: repo}, bson.E{Key: fieldSHA, Value: bson.D{{Key: "$in", Value: shas}}},
		bson.E{Key: fieldDoneAt, Value: bson.D{{Key: "$exists", Value: true}}}), options.Find().SetProjection(bson.D{{Key: fieldSHA, Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find the commits that a model read: %w", err)
	}
	var all []model.Read
	if err = cur.All(ctx, &all); err != nil {
		return nil, fmt.Errorf("decode the commits that a model read: %w", err)
	}
	for i := range all {
		out[all[i].SHA] = true
	}
	return out, nil
}

// note changes the record of a commit and makes it when there is none. Two that make it at
// once meet the unique index, and the second try finds the record.
func (s *Mongo) note(ctx context.Context, projectID bson.ObjectID, repo, sha string, update bson.D) error {
	for try := 1; ; try++ {
		_, err := s.reads.UpdateOne(ctx, ofCommit(ctx, projectID, repo, sha), update, options.UpdateOne().SetUpsert(true))
		if err == nil {
			return nil
		}
		if try > 1 || !mongo.IsDuplicateKeyError(err) {
			return fmt.Errorf("note what a model read: %w", err)
		}
	}
}

// Answered implements secscan.Reads.
func (s *Mongo) Answered(ctx context.Context, projectID bson.ObjectID, repo, sha string, a *model.Answer) error {
	push := bson.D{{Key: "calls", Value: a.Call}}
	if len(a.Findings) > 0 {
		push = append(push, bson.E{Key: "findings", Value: bson.D{{Key: "$each", Value: a.Findings}}})
	}
	if a.Bad != "" { // one entry for each try, so no $addToSet
		push = append(push, bson.E{Key: "bad", Value: a.Bad})
	}
	update := bson.D{{Key: "$push", Value: push}}
	if a.Part != "" {
		update = append(update, bson.E{Key: "$addToSet", Value: bson.D{{Key: fieldParts, Value: a.Part}}})
	}
	return s.note(ctx, projectID, repo, sha, update)
}

// CommitRead implements secscan.Reads.
func (s *Mongo) CommitRead(ctx context.Context, projectID bson.ObjectID, repo, sha string, at time.Time) error {
	return s.note(ctx, projectID, repo, sha, bson.D{{Key: opSet, Value: bson.D{{Key: fieldDoneAt, Value: at}}}})
}

// Spent implements secscan.Reads.
func (s *Mongo) Spent(ctx context.Context, projectID bson.ObjectID, since time.Time) (usd float64, unpriced bool, err error) {
	cur, err := s.reads.Find(ctx, ofProject(ctx, projectID, bson.E{Key: fieldCallsAt, Value: bson.D{{Key: "$gte", Value: since}}}),
		options.Find().SetProjection(bson.D{{Key: "calls", Value: 1}}))
	if err != nil {
		return 0, false, fmt.Errorf("find what the reading cost: %w", err)
	}
	var all []model.Read
	if err = cur.All(ctx, &all); err != nil {
		return 0, false, fmt.Errorf("decode what the reading cost: %w", err)
	}
	for i := range all {
		for _, c := range all[i].Calls {
			if !c.At.Before(since) {
				usd, unpriced = usd+c.USD, unpriced || c.Unpriced > 0
			}
		}
	}
	return usd, unpriced, nil
}
