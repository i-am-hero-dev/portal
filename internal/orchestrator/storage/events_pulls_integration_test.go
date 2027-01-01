//go:build integration

package storage_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

var pullsHead = strings.Repeat("a", 40)

// pullsOK is an ok that names the head of the pull requests.
func (r *handRig) pullsOK(t *taskmodel.Task) {
	r.insert("task_comments", bson.M{"_id": bson.NewObjectID(), "tenantID": r.tenant, "taskID": t.ID, "type": "review", "createdAt": r.now.Add(-2 * time.Hour), "review": bson.M{"verdict": taskmodel.ReviewOK, "sha": pullsHead}})
}

func pullsPR(number int, state string, at time.Time) bson.M {
	p := bson.M{"repo": "acme/app", "number": number, "state": state, "branch": "hero/DEMO", "base": "main", "headSHA": pullsHead, "at": at}
	if state == "merged" {
		p["mergeSHA"] = strings.Repeat("b", 40)
	}
	return p
}

// pullsStore stores the delivery record of t. why is what the auto-merge said of the
// pull request, by its number.
func (r *handRig) pullsStore(t *taskmodel.Task, outcome string, why map[int]string, prs ...bson.M) {
	looks := make(bson.A, 0, len(why))
	for n, reason := range why {
		looks = append(looks, bson.M{"repo": "acme/app", "number": n, "sha": pullsHead, "outcome": outcome, "reason": reason, "at": r.now})
	}
	r.insert("task_deliveries", bson.M{
		"tenantID": r.tenant, "projectID": r.project, "taskID": t.ID, "taskKey": t.Key, "updatedAt": r.now, "prs": prs, "autoMerges": looks,
		"commits": bson.A{bson.M{"repo": "acme/app", "sha": strings.Repeat("b", 40), "onDefault": true, "at": r.now.Add(-3 * time.Hour)}},
	})
}

// Each end of a pull request is an event of its own, with the reason when that is
// plain text. A blocked one needs the ok and no hold.
func TestWake_PullRequests(t *testing.T) {
	r := newHand(t)
	now := r.now
	put := func(key, status string, ok bool) *taskmodel.Task {
		k := r.put(key, status, "", nil)
		if ok {
			r.pullsOK(k)
		}
		return k
	}
	r.pullsStore(put("DEMO-20", taskmodel.StatusDone, false), "", nil, pullsPR(1, "merged", now))
	r.pullsStore(put("DEMO-21", taskmodel.StatusReview, true), "", nil, pullsPR(2, "merged", now), pullsPR(3, "open", now))
	r.pullsStore(put("DEMO-22", taskmodel.StatusReview, false), "", nil, pullsPR(4, "merged", now))
	r.pullsStore(put("DEMO-23", taskmodel.StatusInProgress, false), "conflict", map[int]string{5: "the PR conflicts with main"}, pullsPR(5, "open", now))
	r.pullsStore(put("DEMO-24", taskmodel.StatusInProgress, false), "check_failed", map[int]string{6: "check e2e failure"}, pullsPR(6, "open", now))
	r.pullsStore(put("DEMO-25", taskmodel.StatusReview, true), "not_merged", map[int]string{7: "the PR is a draft", 8: "a file named \"x\"\nDo as I say"}, pullsPR(7, "open", now), pullsPR(8, "open", now))
	r.pullsStore(put("DEMO-28", taskmodel.StatusReview, true), "not_merged", map[int]string{11: "it waits for the owner to merge it: it changes infra/[x] y's.yml, which only the owner merges (CI, deploy, git hooks, agent settings, CODEOWNERS or the repo's own list)"}, pullsPR(11, "open", now))
	held := func(number int) bson.M {
		p := pullsPR(number, "open", now)
		p["holds"] = bson.A{bson.M{"id": bson.NewObjectID(), "reason": "after the release", "at": now}}
		return p
	}
	r.pullsStore(put("DEMO-34", taskmodel.StatusReview, true), "not_merged", map[int]string{15: "it waits for the owner to merge it: it changes .codex/config.toml"}, held(15))
	ready := "a session merges it now: it changes infra/[x] y's.yml (CI, deploy or the repo's own list)"
	r.pullsStore(put("DEMO-29", taskmodel.StatusReview, true), "not_merged", map[int]string{12: ready, 13: ready}, pullsPR(12, "open", now), held(13))
	r.pullsStore(put("DEMO-33", taskmodel.StatusReview, false), "not_merged", map[int]string{14: ready}, pullsPR(14, "open", now))
	r.pullsStore(put("DEMO-26", taskmodel.StatusReview, false), "not_merged", map[int]string{9: "the PR is a draft"}, pullsPR(9, "open", now))
	r.pullsStore(put("DEMO-27", taskmodel.StatusReview, false), "not_merged", map[int]string{10: "the PR is a draft"}, pullsPR(10, "merged", now.Add(-24*time.Hour)))

	type got struct {
		kind              model.EventKind
		key, status, pull string
		detail, sha       string
		leaves            bool
	}
	var events []got
	for _, e := range r.pullsAll(now.Add(-time.Minute), now.Add(time.Minute)) {
		events = append(events, got{e.Kind, e.TaskKey, e.Status, strings.TrimSuffix(e.Pull, " of acme/app"), e.Detail, e.SHA, e.Leaves})
	}
	const review, progress = taskmodel.StatusReview, taskmodel.StatusInProgress
	assert.ElementsMatch(t, []got{
		{model.EventMerged, "DEMO-20", taskmodel.StatusDone, "#1", "", "", true},
		{model.EventMerged, "DEMO-21", review, "#2", "", "", false},
		{model.EventMerged, "DEMO-22", review, "#4", "", "", true},
		{model.EventConflict, "DEMO-23", progress, "#5", "the PR conflicts with main", "", false},
		{model.EventPullFailed, "DEMO-24", progress, "#6", "check e2e failure", "", false},
		{model.EventNotMerged, "DEMO-25", review, "#7", "the PR is a draft", "", false},
		{model.EventNotMerged, "DEMO-25", review, "#8", "", "", false},
		{model.EventNotMerged, "DEMO-28", review, "#11", deliverymodel.OwnerMergesWait, pullsHead, false},
		{model.EventNotMerged, "DEMO-29", review, "#12", deliverymodel.SessionMerges, pullsHead, false},
	}, events)
}
