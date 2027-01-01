package refresh_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// taskIDs give each invented task one id for the whole run.
var taskIDs = map[string]bson.ObjectID{"DEMO-1": bson.NewObjectID(), "DEMO-2": bson.NewObjectID(), "DEMO-7": bson.NewObjectID()}

func task(key string) *taskmodel.Task {
	return &taskmodel.Task{ID: taskIDs[key], Key: key, TenantID: "alice", ProjectID: project}
}

func demoTasks() []*taskmodel.Task { return []*taskmodel.Task{task("DEMO-1"), task("DEMO-2")} }

func verdict(key, result, commit string) *taskmodel.Comment {
	return &taskmodel.Comment{ID: bson.NewObjectID(), TenantID: "alice", TaskID: taskIDs[key], Type: taskmodel.CommentReview,
		CreatedAt: utc.Now(), Review: &taskmodel.Review{Verdict: result, SHA: commit}}
}

func ok(key, letter string) *taskmodel.Comment {
	return verdict(key, taskmodel.ReviewOK, sha(letter))
}

func back(key, letter string) *taskmodel.Comment {
	return verdict(key, taskmodel.ReviewBack, sha(letter))
}

func handOver(key string, at time.Time, letters ...string) *taskmodel.Comment {
	r := &taskmodel.Report{State: taskmodel.ReportReadyForReview}
	for _, l := range letters {
		r.Commits = append(r.Commits, taskmodel.CommitRef{SHA: sha(l)})
	}
	return &taskmodel.Comment{ID: bson.NewObjectID(), TaskID: taskIDs[key], Type: taskmodel.CommentReport, CreatedAt: at, Report: r}
}

// lineAt is a line of acme/app with production at the letter and "tests" required.
func lineAt(production string) *model.Line {
	return &model.Line{TenantID: "alice", ProjectID: project, Repo: "acme/app", Production: sha(production), Checks: []string{"tests"}}
}

func pull(number int, branch, head string) deliverymodel.PR {
	return deliverymodel.PR{Repo: "acme/app", Number: number, State: deliverymodel.PROpen, Branch: branch, HeadSHA: sha(head)}
}

func merged(number int, head, commit string) deliverymodel.PR {
	p := pull(number, "hero/DEMO-1", head)
	p.State, p.MergeSHA = deliverymodel.PRMerged, sha(commit)
	return p
}

func recordOf(key string, prs ...deliverymodel.PR) deliverymodel.Delivery {
	return deliverymodel.Delivery{TaskID: taskIDs[key], TaskKey: key, ProjectID: project, PRs: prs}
}

func passed(name, conclusion string) model.Check {
	return model.Check{Name: name, Status: "completed", Conclusion: conclusion}
}
