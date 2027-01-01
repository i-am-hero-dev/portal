package storage

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"golang.org/x/sync/errgroup"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/mg"
)

// fieldKeeperSession: a runner hosts the agent of the run.
const fieldKeeperSession = "keeperSession"

// recentHosted are the fields a list of sessions shows; the texts of a run stay
// in the database.
var recentHosted = func() (fields bson.D) {
	for _, f := range strings.Fields("tenantID ownerID taskID taskKey title mode pipeline state keeperSession keeperIssue runnerID runnerName " +
		"review.kind orchestrator.projectKey orchestrator.finishAt orchestrator.tick.at orchestrator.tick.fullAt orchestrator.tick.takenAt orchestrator.tick.endedAt hosted sessionHigh sessionID cancelRequested createdAt updatedAt lastBeatAt limit") {
		fields = append(fields, bson.E{Key: f, Value: 1})
	}
	return fields
}()

// RecentHosted returns the person's runs whose agent a runner hosts: all that are
// live or were heard of since recent, and of those before them, back to since, the
// newest up to limit. A live one may work for hours without a change of its state,
// so no limit may count it among the old ones. project "" is every project.
func (s *RunStorage) RecentHosted(ctx context.Context, project string, recent, since time.Time, limit int64) ([]*model.Run, error) {
	from := bson.D{{Key: "$gte", Value: recent}}
	now := bson.A{bson.D{{Key: "live", Value: true}}, bson.D{{Key: "updatedAt", Value: from}}, bson.D{{Key: "lastBeatAt", Value: from}}}
	var lately, older []*model.Run
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) {
		lately, err = s.findHosted(gctx, project, bson.D{{Key: "$or", Value: now}}, 0)
		return err
	})
	g.Go(func() (err error) {
		older, err = s.findHosted(gctx, project, bson.D{{Key: "$nor", Value: now}, {Key: "updatedAt", Value: bson.D{{Key: "$gte", Value: since}}}}, limit)
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, err
	}
	// A run that changed between the two reads may be in both.
	known := make(map[bson.ObjectID]bool, len(lately))
	for _, r := range lately {
		known[r.ID] = true
	}
	older = slices.DeleteFunc(older, func(r *model.Run) bool { return known[r.ID] })
	return slices.Concat(lately, older), nil
}

// findHosted reads hosted runs, the last changed first; limit 0 is no limit.
func (s *RunStorage) findHosted(ctx context.Context, project string, which bson.D, limit int64) ([]*model.Run, error) {
	and := bson.A{which}
	if project != "" {
		and = append(and, ofProject(project))
	}
	filter := mg.MustWithOwner(ctx, bson.D{{Key: fieldKeeperSession, Value: true}, {Key: "$and", Value: and}})
	cur, err := s.coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "updatedAt", Value: -1}}).SetLimit(limit).SetProjection(recentHosted))
	if err != nil {
		return nil, fmt.Errorf("find recent hosted runs: %w", err)
	}
	var out []*model.Run
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode recent hosted runs: %w", err)
	}
	return out, nil
}

// ofProject matches the runs of a project: an orchestrator names its project,
// every other run has the key of a task.
func ofProject(key string) bson.D {
	const orchestrates = "orchestrator.projectKey"
	return bson.D{{Key: "$or", Value: bson.A{
		bson.D{{Key: orchestrates, Value: key}},
		bson.D{{Key: orchestrates, Value: bson.D{{Key: "$in", Value: bson.A{nil, ""}}}}, {Key: "taskKey", Value: bson.D{{Key: "$regex", Value: "^" + regexp.QuoteMeta(key) + "-"}}}},
	}}}
}
