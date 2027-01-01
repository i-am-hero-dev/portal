package storage

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// toDeploy finds the merged tasks that the closing rule keeps open until a deploy, as
// release.CloseFacts.Deployed has it.
func (e *Events) toDeploy(ctx context.Context, b *board) (map[bson.ObjectID]bool, error) {
	var repos []string
	for _, d := range b.merged {
		repos = append(repos, d.NotLiveRepos()...)
	}
	slices.Sort(repos)
	repos = slices.Compact(repos)
	deployed, err := e.records.DeployedRepos(ctx, b.q.ProjectID, repos)
	if err != nil {
		return nil, err
	}
	out := map[bson.ObjectID]bool{}
	for id, d := range b.merged {
		out[id] = len(d.ToDeploy(deployed)) > 0
		d.SetDeployed(deployed) // the checks count from the same merges as the closing
	}
	return out, nil
}

// leftToChecks finds the manual scenarios that other tasks check later, by task, as
// release.CloseFacts.Checked has them.
func (e *Events) leftToChecks(ctx context.Context, tasks []taskmodel.Task) (map[bson.ObjectID][]string, error) {
	var ids []bson.ObjectID
	var keys []string
	for i := range tasks {
		if t := &tasks[i]; len(openManual(t, nil)) > 0 {
			ids, keys = append(ids, t.ID), append(keys, taskmodel.ChecksKey(t.ID))
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	checks, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: "links.key", Value: bson.D{{Key: opIn, Value: keys}}}, {Key: "deletedAt", Value: nil}}, "status", "links")
	if err != nil {
		return nil, err
	}
	out := map[bson.ObjectID][]string{}
	for i := range checks {
		c := &checks[i]
		if c.Status != taskmodel.StatusDone && !c.CanBeHeld() {
			continue
		}
		for _, id := range ids {
			out[id] = append(out[id], c.CheckedScenarios(id)...)
		}
	}
	return out, nil
}

// waitsForMarker: only a deploy is missing, and iamhero closes the task when its marker
// comes. After a day without one somebody has to look.
func waitsForMarker(b *board, t *taskmodel.Task) bool {
	return b.toDeploy[t.ID] && noMarker(b.merged[t.ID], b.q.At) == "" && len(openManual(t, b.checked[t.ID])) == 0
}

func noMarker(d *deliverymodel.Delivery, now time.Time) string {
	if d == nil {
		return ""
	}
	if due := d.MarkerDue(); due.IsZero() || !due.Before(now) {
		return ""
	}
	return "a deploy: no deploy marker has the merge for a day; send the marker when it is on production"
}
