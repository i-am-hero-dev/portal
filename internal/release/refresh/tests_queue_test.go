package refresh_test

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	releasemocks "iamhero.dev/internal/release/mocks"
	"iamhero.dev/internal/release/model"
)

// queue is GitHub Actions with one group for pushes and one for dispatched runs:
// each runs one at a time and keeps one waiting, a newer one throws that out.
type queue struct {
	t              *testing.T
	main           *mainBranch
	runs           []release.TestRun
	begun, removed []string
	err            error
	lost           bool // GitHub takes a start, but its answer does not come
}

func (q *queue) list(context.Context, string, bson.ObjectID, string, string, string) ([]release.TestRun, error) {
	return slices.Clone(q.runs), nil
}

func (q *queue) begin(_ context.Context, _ string, _ bson.ObjectID, _, workflow, id string) error {
	if q.err != nil {
		return q.err
	}
	q.begun = append(q.begun, workflow+" "+id[:1])
	q.add(id, true)
	if q.lost {
		return fmt.Errorf("%w: timeout", release.ErrTestsUnsure)
	}
	return nil
}

func (q *queue) untag(_ context.Context, _ string, _ bson.ObjectID, _, id string) error {
	q.removed = append(q.removed, id[:1])
	return nil
}

// github is GitHub that runs the tests of alice's repo in this queue.
func (q *queue) github() *releasemocks.Tester {
	anything := mock.Anything
	m := releasemocks.NewTester(q.t)
	m.EXPECT().TestRuns(anything, "alice", project, "acme/app", anything, anything).RunAndReturn(q.list).Maybe()
	m.EXPECT().StartTests(anything, "alice", project, "acme/app", anything, anything).RunAndReturn(q.begin).Maybe()
	m.EXPECT().RemoveTestsTag(anything, "alice", project, "acme/app", anything).RunAndReturn(q.untag).Maybe()
	return m
}

func (q *queue) add(id string, dispatched bool) {
	status := "in_progress"
	for i := range q.runs {
		switch r := &q.runs[i]; {
		case r.Dispatched != dispatched || r.Status == "completed":
		case r.Status == "pending":
			r.Status, r.Conclusion = "completed", "cancelled" // no check of it exists
			status = "pending"
		default:
			status = "pending"
		}
	}
	ref := "main"
	if dispatched {
		ref = release.TestsTag(id)
	}
	q.runs = append(q.runs, release.TestRun{SHA: id, Ref: ref, Dispatched: dispatched, Status: status})
	q.show()
}

// show gives the commits whose run works their check: one that waits has none.
func (q *queue) show() {
	for _, r := range q.runs {
		if r.Status == "in_progress" {
			q.main.checks[r.SHA] = []model.Check{{Name: "tests", Status: r.Status}}
		}
	}
}

// push puts a commit on main, whose tests join the queue.
func (q *queue) push(letter, message string) {
	q.main.add(letter, message)
	delete(q.main.checks, sha(letter))
	q.add(sha(letter), false)
}

// end ends the dispatched run that works; the one that waits takes its place.
func (q *queue) end(conclusion string) {
	of := func(status string) *release.TestRun {
		for i := range q.runs {
			if q.runs[i].Dispatched && q.runs[i].Status == status {
				return &q.runs[i]
			}
		}
		return nil
	}
	r := of("in_progress")
	r.Status, r.Conclusion = "completed", conclusion
	q.main.checks[r.SHA] = []model.Check{{Name: "tests", Status: "completed", Conclusion: conclusion}}
	if next := of("pending"); next != nil {
		next.Status = "in_progress"
	}
	q.show()
}
