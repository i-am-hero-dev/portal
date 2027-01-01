// Package storage keeps the release lines and marks in MongoDB.
package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

const (
	fieldProject = "projectID"
	fieldRepo    = "repo"
	fieldProblem = "problem"
	fieldHeads   = "heads"
	opSet        = "$set"
)

var (
	_ release.Lines    = (*Lines)(nil)
	_ release.AllLines = (*Lines)(nil)
)

// Lines keeps one line per project in "release_lines".
type Lines struct{ coll *mongo.Collection }

// NewLines creates the storage.
func NewLines(ses *mg.Session) *Lines { return &Lines{coll: ses.Collection("release_lines")} }

// EnsureIndexes: one line per project of a tenant; repo and commit for the
// webhook, which knows no tenant.
func (s *Lines) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldProject, Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: fieldRepo, Value: 1}}},
	}); err != nil {
		return fmt.Errorf("release line indexes: %w", err)
	}
	return nil
}

// Get implements release.Lines.
func (s *Lines) Get(ctx context.Context, projectID bson.ObjectID) (*model.Line, error) {
	var l model.Line
	err := s.coll.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldProject, Value: projectID}})).Decode(&l)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, release.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find release line: %w", err)
	}
	return &l, nil
}

// SetProduction implements release.Lines.
func (s *Lines) SetProduction(ctx context.Context, projectID bson.ObjectID, repo, sha string, at time.Time) error {
	return s.set(ctx, projectID, bson.D{{Key: fieldRepo, Value: repo}, {Key: "production", Value: sha}, {Key: "productionAt", Value: at}})
}

// SetChecks implements release.Lines.
func (s *Lines) SetChecks(ctx context.Context, projectID bson.ObjectID, names []string, from string) error {
	// First the time: a read of the line in between must not trust old results.
	filter := mg.MustWithTenant(ctx, bson.D{{Key: fieldProject, Value: projectID},
		{Key: "checks", Value: bson.D{{Key: "$not", Value: bson.D{{Key: "$all", Value: names}}}}}})
	if _, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: opSet, Value: bson.D{{Key: "checksAddedAt", Value: utc.Now()}}}}); err != nil {
		return fmt.Errorf("note a new required check: %w", err)
	}
	fields := bson.D{{Key: "checks", Value: names}}
	if from != "" {
		fields = append(fields, bson.E{Key: "checksFrom", Value: from})
	}
	return s.set(ctx, projectID, fields)
}

// set writes fields of the project's line, creating it.
func (s *Lines) set(ctx context.Context, projectID bson.ObjectID, fields bson.D) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: fieldProject, Value: projectID}})
	if _, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: opSet, Value: fields}}, options.UpdateOne().SetUpsert(true)); err != nil {
		return fmt.Errorf("save release line: %w", err)
	}
	return nil
}

// SaveRead implements release.Lines.
func (s *Lines) SaveRead(ctx context.Context, l *model.Line) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: fieldProject, Value: l.ProjectID}, {Key: fieldRepo, Value: l.Repo}})
	_, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: opSet, Value: bson.D{
		{Key: "base", Value: l.Base}, {Key: "branch", Value: l.Branch}, {Key: "head", Value: l.Head},
		{Key: "offBranch", Value: l.OffBranch}, {Key: "total", Value: l.Total}, {Key: "commits", Value: l.Commits},
		{Key: "shipped", Value: l.Shipped}, {Key: "shippedIn", Value: l.ShippedIn},
		{Key: "readAt", Value: l.ReadAt}, {Key: fieldProblem, Value: ""},
	}}})
	if err != nil {
		return fmt.Errorf("save the commits of a release line: %w", err)
	}
	return nil
}

// SaveProblem implements release.Lines.
func (s *Lines) SaveProblem(ctx context.Context, projectID bson.ObjectID, problem string) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: fieldProject, Value: projectID}})
	if _, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: opSet, Value: bson.D{{Key: fieldProblem, Value: problem}}}}); err != nil {
		return fmt.Errorf("save the problem of a release line: %w", err)
	}
	return nil
}

// OfRepo implements release.AllLines.
func (s *Lines) OfRepo(ctx context.Context, repo string) ([]model.Line, error) {
	cur, err := s.coll.Find(ctx, bson.D{{Key: fieldRepo, Value: repo}}, options.Find().SetProjection(bson.D{{Key: "commits", Value: 0}}))
	if err != nil {
		return nil, fmt.Errorf("release lines of a repo: %w", err)
	}
	var out []model.Line
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode release lines: %w", err)
	}
	return out, nil
}

// Repos implements release.AllLines.
func (s *Lines) Repos(ctx context.Context) ([]string, error) {
	var out []string
	if err := s.coll.Distinct(ctx, fieldRepo, bson.D{{Key: fieldRepo, Value: bson.D{{Key: "$gt", Value: ""}}}}).Decode(&out); err != nil {
		return nil, fmt.Errorf("repos of release lines: %w", err)
	}
	return out, nil
}

// CheckFinished implements release.AllLines.
func (s *Lines) CheckFinished(ctx context.Context, repo, sha, check string) (bool, error) {
	filter := bson.D{{Key: fieldRepo, Value: repo}, {Key: "checks", Value: check},
		{Key: "$or", Value: bson.A{bson.D{{Key: "commits.sha", Value: sha}}, bson.D{{Key: "checksFrom", Value: model.ChecksFromPull}}, bson.D{{Key: fieldHeads, Value: sha}}}}}
	res, err := s.coll.UpdateMany(ctx, filter, noteCheck(sha, utc.Now()))
	if err != nil {
		return false, fmt.Errorf("note a finished check on release lines: %w", err)
	}
	return res.MatchedCount > 0, nil
}

// noteCheck keeps one note of sha, with the newest time: two writes may come in
// the other order than their times. When there is no room the first note goes, and
// the newest time of all that went stays.
func noteCheck(sha string, at time.Time) mongo.Pipeline {
	const notes, all = "checkNotes", "$checkNotes"
	where := func(op string) bson.D {
		return bson.D{{Key: "$filter", Value: bson.D{
			{Key: "input", Value: bson.D{{Key: "$ifNull", Value: bson.A{all, bson.A{}}}}},
			{Key: "cond", Value: bson.D{{Key: op, Value: bson.A{"$$this.sha", sha}}}},
		}}}
	}
	times := bson.D{{Key: "$map", Value: bson.D{{Key: "input", Value: where("$eq")}, {Key: "in", Value: "$$this.at"}}}}
	newest := bson.D{{Key: "$max", Value: bson.D{{Key: "$concatArrays", Value: bson.A{times, bson.A{at}}}}}}
	note := bson.D{{Key: "sha", Value: sha}, {Key: "at", Value: newest}}
	oldest := bson.D{{Key: "$getField", Value: bson.D{{Key: "field", Value: "at"}, {Key: "input", Value: bson.D{{Key: "$first", Value: all}}}}}}
	full := bson.D{{Key: "$gt", Value: bson.A{bson.D{{Key: "$size", Value: all}}, model.MaxCheckNotes}}}
	return mongo.Pipeline{
		{{Key: opSet, Value: bson.D{{Key: notes, Value: bson.D{{Key: "$concatArrays", Value: bson.A{where("$ne"), bson.A{note}}}}}}}},
		{{Key: opSet, Value: bson.D{
			{Key: "notesLostAt", Value: bson.D{{Key: "$cond", Value: bson.A{full, bson.D{{Key: "$max", Value: bson.A{"$notesLostAt", oldest}}}, "$notesLostAt"}}}},
			{Key: notes, Value: bson.D{{Key: "$slice", Value: bson.A{all, -model.MaxCheckNotes}}}},
		}}},
	}
}

// pushLast appends v to an array field and keeps its last limit values.
func pushLast(field string, v any, limit int) bson.D {
	return bson.D{{Key: "$push", Value: bson.D{{Key: field, Value: bson.D{{Key: "$each", Value: bson.A{v}}, {Key: "$slice", Value: -limit}}}}}}
}

// AddHead implements release.AllLines.
func (s *Lines) AddHead(ctx context.Context, repo, sha string) (bool, error) {
	n, err := s.coll.CountDocuments(ctx, bson.D{{Key: fieldRepo, Value: repo}}, options.Count().SetLimit(1))
	if err != nil {
		return false, fmt.Errorf("find release lines: %w", err)
	}
	if n == 0 {
		return false, nil
	}
	filter := bson.D{{Key: fieldRepo, Value: repo}, {Key: fieldHeads, Value: bson.D{{Key: "$ne", Value: sha}}}}
	if _, err = s.coll.UpdateMany(ctx, filter, pushLast(fieldHeads, sha, model.MaxHeads)); err != nil {
		return false, fmt.Errorf("remember the head of a released branch: %w", err)
	}
	return true, nil
}
