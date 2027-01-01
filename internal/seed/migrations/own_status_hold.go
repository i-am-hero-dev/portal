package migrations

import (
	"context"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// NoOwnStatusHold stops the update while a project has a workflow status that
// people named hold themselves, or tasks left in one: the name is built in now.
// It only reads. The old hub still runs during an update and can save the old
// workflow over any rename, so a person renames the status. It can do that after
// the migrations too, when the new hub did not start, so every update looks.
// Tasks count as well: the old hub lets a status go that only subtasks have.
//
// The tasks that wait for something are moved to the built-in hold by each start
// of the hub (TaskService.SettleHolds).
func NoOwnStatusHold(session *mg.Session) func(ctx context.Context) error {
	return func(ctx context.Context) error { return refuseOwnHold(ctx, session) }
}

func refuseOwnHold(ctx context.Context, session *mg.Session) error {
	tasks, err := tasksInOwnHold(ctx, session)
	if err != nil {
		return err
	}
	inHold := bson.A{}
	for id := range tasks {
		inHold = append(inHold, id)
	}
	cur, err := session.Collection("projects").Find(ctx, bson.D{
		{Key: "deletedAt", Value: nil},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: "settings.statusWorkflow.statuses", Value: taskmodel.StatusHold}},
			bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: inHold}}}},
		}},
	}, options.Find().SetProjection(bson.D{{Key: "key", Value: 1}}).SetSort(bson.D{{Key: "key", Value: 1}}))
	if err != nil {
		return fmt.Errorf("read projects with a status hold: %w", err)
	}
	var projects []struct {
		ID  bson.ObjectID `bson:"_id"`
		Key string        `bson:"key"`
	}
	if err = cur.All(ctx, &projects); err != nil {
		return fmt.Errorf("decode projects with a status hold: %w", err)
	}
	if len(projects) == 0 {
		return nil
	}
	names := make([]string, len(projects))
	for i, p := range projects {
		names[i] = fmt.Sprintf("%s (/projects/%s/settings/workflow, %s)", p.Key, p.ID.Hex(), nameTasks(tasks[p.ID]))
	}
	return fmt.Errorf("these projects have a status of their own named \"hold\", or tasks in it, and that name is built in from this version on: %s. "+
		"In the version you had before (start it again if it is down): (1) if the workflow has no \"hold\" any more, add it again; add a status with another name, "+
		"allow the transition from \"hold\" to it and those you need from it, and save; "+
		"(2) move these tasks and subtasks from \"hold\" to it; (3) remove \"hold\", save, and update again. "+
		"If the new version runs already, do it there: cancel each of these tasks and reopen it in another status "+
		"(leave other tasks on hold alone, they wait for something), "+
		"then remove \"hold\" from the workflow. "+
		"The workflow page does not save while the project has cancelled or someday tasks: "+
		"reopen them first and put them back after", strings.Join(names, "; "))
}

// namedTasks is how many tasks of a project the refusal names.
const namedTasks = 20

// tasksInOwnHold is the keys of the tasks, by project, in a hold that is not the
// built-in one: a task that waits has the status it goes back to in heldFrom.
func tasksInOwnHold(ctx context.Context, session *mg.Session) (map[bson.ObjectID][]string, error) {
	cur, err := session.Collection("tasks").Find(ctx, bson.D{
		{Key: "deletedAt", Value: nil},
		{Key: "status", Value: taskmodel.StatusHold},
		{Key: "heldFrom", Value: bson.D{{Key: "$in", Value: bson.A{nil, ""}}}},
	}, options.Find().SetProjection(bson.D{{Key: "projectID", Value: 1}, {Key: "key", Value: 1}}).SetSort(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("read tasks in a status hold: %w", err)
	}
	var rows []struct {
		ProjectID bson.ObjectID `bson:"projectID"`
		Key       string        `bson:"key"`
	}
	if err = cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode tasks in a status hold: %w", err)
	}
	keys := map[bson.ObjectID][]string{}
	for i := range rows {
		keys[rows[i].ProjectID] = append(keys[rows[i].ProjectID], rows[i].Key)
	}
	return keys, nil
}

func nameTasks(keys []string) string {
	switch n := len(keys); {
	case n == 0:
		return "no tasks in it"
	case n > namedTasks:
		return fmt.Sprintf("tasks %s and %d more", strings.Join(keys[:namedTasks], ", "), n-namedTasks)
	default:
		return "tasks " + strings.Join(keys, ", ")
	}
}
