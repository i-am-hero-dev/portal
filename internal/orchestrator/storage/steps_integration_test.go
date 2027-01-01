//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const head = "1111111111111111111111111111111111111111"

func TestEvents_StepsAndOpenPulls(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	ctx := tenant.Set(context.Background(), "alice")
	project, now := bson.NewObjectID(), utc.Now()
	var tasks []*taskmodel.Task
	// add is a task with an open pull request and these verdicts, "" for none.
	add := func(pr deliverymodel.PR, merges []deliverymodel.AutoMerge, verdicts ...taskmodel.Review) *taskmodel.Task {
		k := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-" + string(rune('1'+len(tasks)))}
		tasks = append(tasks, k)
		_, err := ses.Collection("task_deliveries").InsertOne(ctx, &deliverymodel.Delivery{ID: bson.NewObjectID(), TenantID: "alice", ProjectID: project,
			TaskID: k.ID, TaskKey: k.Key, PRs: []deliverymodel.PR{pr}, AutoMerges: merges})
		require.NoError(t, err)
		for i := range verdicts {
			_, err = ses.Collection("task_comments").InsertOne(ctx, &taskmodel.Comment{ID: bson.NewObjectID(), TenantID: "alice", TaskID: k.ID,
				Review: &verdicts[i], CreatedAt: now.Add(time.Duration(i) * time.Second)})
			require.NoError(t, err)
		}
		return k
	}
	pr := func(number int, repo string) deliverymodel.PR {
		return deliverymodel.PR{Repo: repo, Number: number, State: deliverymodel.PROpen, HeadSHA: head, Branch: "hero/DEMO-" + string(rune('0'+number))}
	}
	ok := taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: head}
	old := taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: "2222222"}
	back := taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: head}
	conflict := []deliverymodel.AutoMerge{{Repo: "acme/app", Number: 2, SHA: head, Outcome: deliverymodel.AutoMergeConflict}}
	moved := []deliverymodel.AutoMerge{{Repo: "acme/app", Number: 4, SHA: head, Outcome: deliverymodel.AutoMergeCheckFailed}}

	atHead := add(pr(1, "acme/app"), nil, ok)
	sentBack := add(pr(2, "Acme/App"), conflict, ok)
	backed := add(pr(3, "acme/app"), nil, old, back)
	stale := add(pr(4, "acme/app"), moved, old) // an ok, then a new head that failed
	same := add(pr(1, "ACME/app"), nil)         // the pull request of the first, named twice

	events := storage.NewEvents(ses)
	got, err := events.Steps(ctx, tasks)
	require.NoError(t, err)
	assert.Equal(t, map[bson.ObjectID]orchestrator.Step{
		atHead.ID: orchestrator.StepApproved, sentBack.ID: orchestrator.StepApproved,
		backed.ID: orchestrator.StepOpenPR, // stale has no ok of its head and no back: a task to start
	}, got, "%s has no own branch, %s no ok of its head", same.Key, stale.Key)

	n, err := events.OpenPulls(ctx, project)
	require.NoError(t, err)
	assert.Equal(t, 4, n)
}
