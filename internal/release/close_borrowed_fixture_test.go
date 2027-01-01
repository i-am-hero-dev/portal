package release_test

import (
	"context"
	"slices"
	"strings"

	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/mocks"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
)

const shop, app = "acme/shop", "acme/app"

// The task under test and two others that hold and review its commits.
var taskT, taskF, taskG = bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()

func hash(letter string) string { return strings.Repeat(letter, 40) }

func minute(n int) time.Time { return time.Date(2026, 12, 1, 10, n, 0, 0, time.UTC) }

func ok(task bson.ObjectID, at int, sha string) *taskmodel.Comment {
	return &taskmodel.Comment{TaskID: task, AuthorID: "t#codex-1", CreatedAt: minute(at), Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: sha}}
}

func back(task bson.ObjectID, at int, sha string) *taskmodel.Comment {
	c := ok(task, at, sha)
	c.Review.Verdict = taskmodel.ReviewBack
	return c
}

func withdrawal(task bson.ObjectID, at int, sha string) *taskmodel.Comment {
	c := back(task, at, "")
	c.Review.TakesBack = sha
	return c
}

func commit(repo, letter string) deliverymodel.Commit {
	return deliverymodel.Commit{Repo: repo, SHA: hash(letter), At: minute(1), OnDefault: true}
}

func mergedPR(head string, commits ...string) deliverymodel.PR {
	return deliverymodel.PR{Repo: shop, Number: 1, State: deliverymodel.PRMerged, HeadSHA: head, Commits: commits}
}

func holder(task bson.ObjectID, prs ...deliverymodel.PR) deliverymodel.Delivery {
	return deliverymodel.Delivery{TaskID: task, PRs: prs}
}

type borrowedWork struct {
	rec          deliverymodel.Delivery
	holders      []deliverymodel.Delivery
	mine, theirs []*taskmodel.Comment
	reported     []string // by the hand-over at minute handed
	handed       int
}

func (w *borrowedWork) elsewhere(t *testing.T, named []string) delivery.Others {
	records, filed := mocks.NewStorage(t), mocks.NewFiled(t)
	records.EXPECT().HoldingAny(mock.Anything, mock.Anything).RunAndReturn(w.holding).Maybe()
	filed.EXPECT().Verdicts(mock.Anything, mock.Anything).Return(w.theirs, nil).Maybe()
	w.rec.TaskID = taskT
	there, err := delivery.Elsewhere(t.Context(), records, filed, taskT, &w.rec, named)
	require.NoError(t, err)
	return there
}

// holding is the mock's answer: only the records that have one of the asked commits.
func (w *borrowedWork) holding(_ context.Context, asked []string) (out []deliverymodel.Delivery, err error) {
	for _, d := range w.holders {
		var have []string
		for _, c := range d.Commits {
			have = append(have, c.SHA)
		}
		for _, pr := range d.PRs {
			have = append(append(have, pr.HeadSHA), pr.Commits...)
		}
		if slices.ContainsFunc(have, func(sha string) bool {
			return slices.ContainsFunc(asked, func(a string) bool { return len(a) >= 7 && strings.HasPrefix(sha, a) })
		}) {
			out = append(out, d)
		}
	}
	return out, nil
}

func (w *borrowedWork) handOver() *taskmodel.Comment {
	r := &taskmodel.Report{State: taskmodel.ReportReadyForReview}
	for _, sha := range w.reported {
		r.Commits = append(r.Commits, taskmodel.CommitRef{SHA: sha})
	}
	return &taskmodel.Comment{Report: r, CreatedAt: minute(w.handed)}
}

// closing is what the release gate says, fed as its service feeds it.
func (w *borrowedWork) closing(t *testing.T) []string {
	f := &release.CloseFacts{Task: &taskmodel.Task{Key: "DEMO-1", Status: taskmodel.StatusReview}, Delivery: &w.rec, HandOver: w.handOver()}
	for _, c := range w.mine {
		f.Verdicts = append(f.Verdicts, release.VerdictOf("DEMO-1", c))
	}
	if f.AsksOthers() {
		there := w.elsewhere(t, append(taskmodel.Named(w.mine), w.reported...))
		f.Lines = there.Lines
		for _, c := range there.Verdicts {
			f.Covering = append(f.Covering, release.VerdictOf("DEMO-1", c))
		}
	}
	return release.NotClosable(f)
}

// reviewed is what the review gate says of one commit: by the task's verdicts, then with
// those of the others.
func (w *borrowedWork) reviewed(t *testing.T, sha string) bool {
	own := delivery.Lines(&w.rec)
	if has, _ := taskmodel.HasOK(w.mine, sha, own, false); has {
		return true
	}
	there := w.elsewhere(t, append(taskmodel.Named(w.mine), sha))
	all := taskmodel.WithOthers(w.mine, taskmodel.Bearing(w.mine, there.Verdicts, there.Lines, sha, false))
	has, _ := taskmodel.HasOK(all, sha, there.Lines, false)
	return has
}

// ended is whether a check of sha that gave no verdict at minute n counts as answered.
func (w *borrowedWork) ended(t *testing.T, sha string, n int) bool {
	there := w.elsewhere(t, append(taskmodel.Named(w.mine), sha))
	all := taskmodel.WithOthers(w.mine, taskmodel.Bearing(w.mine, there.Verdicts, there.Lines, sha, false))
	review := &taskmodel.EndedReview{SHA: sha, Ended: minute(n), NoVerdict: true, Needs: taskmodel.Needs(there.Lines, sha)}
	return taskmodel.OKAnswers(all, review) != nil
}
