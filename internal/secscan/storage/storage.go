// Package storage keeps the security scans and their findings in MongoDB.
package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/mg"
)

const (
	fieldTenant  = "tenantID"
	fieldProject = "projectID"
	fieldDays    = "everyDays"
	fieldVersion = "version"
	fieldRepos   = "repos"
	fieldRepo    = "repo"
	fieldSHA     = "sha"
	fieldRule    = "rule"
	fieldPathID  = "pathID"
	fieldOffs    = "offs"
	fieldFound   = "foundAt"

	fieldModels    = "models"
	fieldReadOffs  = "readOffs"
	fieldReadRepos = "readRepos"
	fieldCallsAt   = "calls.at"
	fieldParts     = "parts"
	fieldDoneAt    = "doneAt"
	opSet          = "$set"
)

var (
	_ secscan.Store = (*Mongo)(nil)
	_ secscan.Reads = (*Mongo)(nil)
)

// Mongo implements secscan.Store and secscan.Reads.
type Mongo struct{ scans, findings, reads *mongo.Collection }

// New creates the storage.
func New(ses *mg.Session) *Mongo {
	return &Mongo{scans: ses.Collection("security_scans"), findings: ses.Collection("security_findings"), reads: ses.Collection("security_reads")}
}

// EnsureIndexes: one scan per project; a finding once per place, and the newest first.
func (s *Mongo) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.scans, []mongo.IndexModel{
		{Keys: bson.D{{Key: fieldTenant, Value: 1}, {Key: fieldProject, Value: 1}}, Options: options.Index().SetUnique(true)},
	}); err != nil {
		return fmt.Errorf("security scan indexes: %w", err)
	}
	if _, err := mg.EnsureIndexes(ctx, s.findings, []mongo.IndexModel{
		{
			Keys: bson.D{
				{Key: fieldTenant, Value: 1}, {Key: fieldProject, Value: 1}, {Key: fieldRepo, Value: 1}, {Key: fieldRule, Value: 1},
				{Key: fieldPathID, Value: 1}, {Key: fieldSHA, Value: 1}, {Key: "line", Value: 1},
			},
			Options: options.Index().SetUnique(true),
		},
		{Keys: bson.D{{Key: fieldTenant, Value: 1}, {Key: fieldProject, Value: 1}, {Key: fieldFound, Value: -1}, {Key: "_id", Value: -1}}},
		{Keys: waitingOrder, Options: options.Index().SetPartialFilterExpression(bson.D{{Key: fieldWaits, Value: true}})},
		holdIndex(),
		tellIndex(),
	}); err != nil {
		return fmt.Errorf("security finding indexes: %w", err)
	}
	return s.ensureReads(ctx)
}

func ofProject(ctx context.Context, projectID bson.ObjectID, more ...bson.E) bson.D {
	return mg.MustWithTenant(ctx, append(bson.D{{Key: fieldProject, Value: projectID}}, more...))
}

// Get implements secscan.Store.
func (s *Mongo) Get(ctx context.Context, projectID bson.ObjectID) (*model.Scan, error) {
	out := model.Scan{ProjectID: projectID}
	if err := s.scans.FindOne(ctx, ofProject(ctx, projectID)).Decode(&out); err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return nil, fmt.Errorf("find security scan: %w", err)
	}
	return &out, nil
}

// SetInterval implements secscan.Store. Only this creates the record, so one that is
// there has a version, and an insert for version 0 meets the unique index.
func (s *Mongo) SetInterval(ctx context.Context, projectID bson.ObjectID, version, days int, models bool) error {
	offs, readOffs := 0, 0
	if days == 0 {
		offs = 1
	}
	if !models {
		readOffs = 1
	}
	update := bson.D{
		{Key: opSet, Value: bson.D{{Key: fieldDays, Value: days}, {Key: fieldModels, Value: models}}},
		{Key: "$inc", Value: bson.D{{Key: fieldVersion, Value: 1}, {Key: fieldOffs, Value: offs}, {Key: fieldReadOffs, Value: readOffs}}},
	}
	if days == 0 || !models { // each commit costs money, so those of the time without it are left out
		update = append(update, bson.E{Key: "$unset", Value: bson.D{{Key: fieldReadRepos, Value: ""}, {Key: "last.read", Value: ""}}})
	}
	res, err := s.scans.UpdateOne(ctx, ofProject(ctx, projectID, bson.E{Key: fieldVersion, Value: version}), update, options.UpdateOne().SetUpsert(version == 0))
	if mongo.IsDuplicateKeyError(err) || err == nil && res.MatchedCount+res.UpsertedCount == 0 {
		return secscan.ErrChanged
	}
	if err != nil {
		return fmt.Errorf("save the scan interval: %w", err)
	}
	return nil
}

// On implements secscan.Store.
func (s *Mongo) On(ctx context.Context) ([]model.Scan, error) {
	return s.all(ctx, bson.D{{Key: fieldDays, Value: bson.D{{Key: "$gt", Value: 0}}}})
}

// all finds scans of every tenant.
func (s *Mongo) all(ctx context.Context, filter bson.D) ([]model.Scan, error) {
	cur, err := s.scans.Find(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("find security scans: %w", err)
	}
	var out []model.Scan
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode security scans: %w", err)
	}
	return out, nil
}

// Move implements secscan.Store.
func (s *Mongo) Move(ctx context.Context, projectID bson.ObjectID, offs int, repo, from, to string) error {
	return s.move(ctx, projectID, isOn(offs), fieldRepos, (*model.Scan).Checkpoint, repo, from, to)
}

func isOn(offs int) []bson.E {
	return []bson.E{{Key: fieldDays, Value: bson.D{{Key: "$gt", Value: 0}}}, {Key: fieldOffs, Value: offs}}
}

// move moves one of the two lists of checkpoints, repos, under the conditions of on.
func (s *Mongo) move(ctx context.Context, projectID bson.ObjectID, on []bson.E, repos string, where func(*model.Scan, string) string, repo, from, to string) error {
	filter := ofProject(ctx, projectID, append(on, bson.E{Key: repos, Value: bson.D{{Key: "$elemMatch", Value: bson.D{{Key: fieldRepo, Value: repo}, {Key: fieldSHA, Value: from}}}}})...)
	update := bson.D{{Key: opSet, Value: bson.D{{Key: repos + ".$.sha", Value: to}}}}
	if from == "" {
		filter = ofProject(ctx, projectID, append(on, bson.E{Key: repos + ".repo", Value: bson.D{{Key: "$ne", Value: repo}}})...)
		update = bson.D{{Key: "$push", Value: bson.D{{Key: repos, Value: model.Checkpoint{Repo: repo, SHA: to}}}}}
	}
	res, err := s.scans.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("move the scan of %s: %w", repo, err)
	}
	if res.MatchedCount > 0 {
		return nil
	}
	now, err := s.Get(ctx, projectID)
	if err != nil {
		return err
	}
	if where(now, repo) != to { // else an earlier try did it
		return secscan.ErrMoved
	}
	return nil
}

// Pass implements secscan.Store.
func (s *Mongo) Pass(ctx context.Context, projectID bson.ObjectID, repo, from, to string) error {
	return s.pass(ctx, projectID, fieldRepos, "last.problems", repo, from, to)
}

func (s *Mongo) pass(ctx context.Context, projectID bson.ObjectID, repos, problems, repo, from, to string) error {
	res, err := s.scans.UpdateOne(ctx,
		ofProject(ctx, projectID,
			bson.E{Key: fieldDays, Value: bson.D{{Key: "$gt", Value: 0}}},
			bson.E{Key: repos, Value: bson.D{{Key: "$elemMatch", Value: bson.D{{Key: fieldRepo, Value: repo}, {Key: fieldSHA, Value: from}}}}},
			bson.E{Key: problems, Value: bson.D{{Key: "$elemMatch", Value: bson.D{{Key: fieldRepo, Value: repo}, {Key: "from", Value: from}, {Key: "head", Value: to}}}}},
		),
		bson.D{{Key: opSet, Value: bson.D{{Key: repos + ".$[r].sha", Value: to}, {Key: problems + ".$[p].passed", Value: true}}}},
		options.UpdateOne().SetArrayFilters([]any{bson.D{{Key: "r.repo", Value: repo}}, bson.D{{Key: "p.repo", Value: repo}}}),
	)
	if err != nil {
		return fmt.Errorf("pass the scan of %s: %w", repo, err)
	}
	if res.MatchedCount == 0 {
		return secscan.ErrMoved
	}
	return nil
}

// Finish implements secscan.Store.
func (s *Mongo) Finish(ctx context.Context, projectID bson.ObjectID, r *model.Result) (accepted *model.Result, stored bool, err error) {
	res, err := s.scans.UpdateOne(ctx, ofProject(ctx, projectID,
		bson.E{Key: fieldDays, Value: bson.D{{Key: "$gt", Value: 0}}}, bson.E{Key: fieldOffs, Value: r.Offs},
		bson.E{Key: "last.startedAt", Value: bson.D{{Key: "$not", Value: bson.D{{Key: "$gte", Value: r.StartedAt}}}}},
	), bson.D{{Key: opSet, Value: bson.D{{Key: "last", Value: r}}}})
	if err != nil {
		return nil, false, fmt.Errorf("store the end of a scan: %w", err)
	}
	if res.MatchedCount > 0 {
		return r, true, nil
	}
	now, err := s.Get(ctx, projectID)
	if err != nil {
		return nil, false, err
	}
	// MongoDB keeps milliseconds, so the time is compared as it is stored.
	if now.Last == nil || now.Last.StartedAt.UnixMilli() != r.StartedAt.UnixMilli() {
		return nil, false, nil
	}
	return now.Last, false, nil
}
