package service_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

var pullsHeadSHA = strings.Repeat("a", 40)

func pullsEvent(kind model.EventKind, key, status, pull, detail string) model.Event {
	return model.Event{Kind: kind, TaskKey: key, Status: status, Pull: "#" + pull + " of acme/app", Detail: detail}
}

// Each end of a pull request is named with its reason. Only what somebody has to act on
// starts a run.
func TestWake_PullRequests(t *testing.T) {
	s := newWakes(t)
	const review, progress, done = taskmodel.StatusReview, taskmodel.StatusInProgress, taskmodel.StatusDone
	quiet := pullsEvent(model.EventMerged, "DEMO-20", done, "1", "")
	quiet.Leaves = true
	s.happen(quiet, pullsEvent(model.EventMerged, "DEMO-21", review, "2", ""))
	s.next()
	require.Len(t, s.texts, 1, "iamhero closed the one, and the other has an open one left")

	last := pullsEvent(model.EventMerged, "DEMO-22", review, "4", "")
	last.Leaves = true
	owners := pullsEvent(model.EventNotMerged, "DEMO-28", review, "11", deliverymodel.OwnerMergesWait)
	left := pullsEvent(model.EventNotMerged, "DEMO-29", review, "12", deliverymodel.SessionMerges)
	owners.SHA, left.SHA = pullsHeadSHA, pullsHeadSHA
	s.happen(last,
		pullsEvent(model.EventConflict, "DEMO-23", progress, "5", "the PR conflicts with main"),
		pullsEvent(model.EventPullFailed, "DEMO-24", progress, "6", "check e2e failure"),
		pullsEvent(model.EventNotMerged, "DEMO-25", review, "7", "the PR is a draft"),
		pullsEvent(model.EventNotMerged, "DEMO-25", review, "8", ""),
		owners, left)
	s.next()
	require.Len(t, s.texts, 2)
	why := s.woke()
	for _, want := range []string{
		"DEMO-22 had its last pull request #4 of acme/app merged",
		"DEMO-23 has a conflict in pull request #5 of acme/app",
		"DEMO-24 has pull request #6 of acme/app with a check that did not pass: 'check e2e failure'",
		"DEMO-25 has its ok, but pull request #7 of acme/app is not merged, because: 'the PR is a draft'",
		"DEMO-25 has its ok, but pull request #8 of acme/app is not merged, because: a comment on the task says why",
		"DEMO-28 has its ok, but pull request #11 of acme/app is not merged, because: 'it waits for the owner to merge it'. When the comment on the task says that it limits what agents may do, ask the owner once for this permission. Their yes is only that: after it give the merge to a session for tasks. The text says: right before the merge read get_task and list_open_prs; squash-merge only while its head is " + pullsHeadSHA + ", the ok of that head and its checks stand and no hold is on it",
		"DEMO-29 has its ok and green checks, and iamhero leaves the merge of pull request #12 of acme/app to a session: give it in this run with assign_task to a session for tasks, and ask nobody. The text says: right before the merge read get_task and list_open_prs; squash-merge only while its head is " + pullsHeadSHA + ", the ok of that head and its checks stand and no hold is on it, of the pull request or of its tier",
	} {
		assert.Contains(t, why, want)
	}
}

// The heartbeat names a task with its ok whose pull request stands still, says what
// is missing, and does not say that nothing is.
func TestWake_APullRequestThatStandsStill(t *testing.T) {
	s := newWakes(t)
	s.stuck = []model.Event{{Kind: model.EventUnclosed, At: s.now(), TaskKey: "DEMO-3", Status: taskmodel.StatusReview, Detail: "Missing is the merge of pull request #5 of acme/app"}}
	s.beat()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "DEMO-3 has its ok and is not closed. Missing is the merge of pull request #5 of acme/app")
	assert.NotContains(t, s.woke(), "DEMO-3 has its ok, waits for nothing")
}
