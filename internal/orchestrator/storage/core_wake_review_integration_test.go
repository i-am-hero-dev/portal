//go:build integration

package storage_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// Each line that asks for a review has the whole head of the open pull requests of the
// task, as it is when it is read.
func TestWake_NamesTheHeadToReview(t *testing.T) {
	r := newHand(t)
	first, pushed, other := strings.Repeat("a1", 20), strings.Repeat("b2", 20), strings.Repeat("c3", 20)
	k := r.coreInReview("DEMO-2", r.now)
	r.coreInReview("DEMO-3", r.now)
	r.insert("task_deliveries", bson.M{
		"tenantID": r.tenant, "projectID": r.project, "taskID": k.ID, "taskKey": k.Key, "prs": bson.A{
			bson.M{"repo": "acme/app", "number": 7, "state": "open", "branch": "hero/DEMO-2", "headSHA": first},
			bson.M{"repo": "acme/app", "number": 8, "state": "open", "branch": "names-DEMO-2", "headSHA": other},
			bson.M{"repo": "acme/app", "number": 9, "state": "open", "branch": "hero/DEMO-2", "headSHA": other, "fork": true},
			bson.M{"repo": "acme/app", "number": 5, "state": "closed", "branch": "hero/DEMO-2", "headSHA": other},
		},
	})
	q := coreQuery{since: r.now.Add(-time.Minute), until: r.now.Add(time.Minute)}
	heads := func(kind model.EventKind) map[string][]model.Head {
		out := map[string][]model.Head{}
		for _, e := range r.coreKind(q, kind) {
			out[e.TaskKey] = e.Heads
		}
		return out
	}
	of := func(sha string) []model.Head { return []model.Head{{SHA: sha, Pull: "#7 of acme/app"}} }
	got := heads(model.EventReview)
	assert.Equal(t, of(first), got["DEMO-2"])
	assert.Empty(t, got["DEMO-3"], "it has no pull request")

	_, err := r.ses.Collection("task_deliveries").UpdateMany(r.ctx, bson.M{"taskID": k.ID}, bson.M{"$set": bson.M{"prs.0.headSHA": pushed}})
	require.NoError(t, err)
	r.insert("agent_runs", bson.M{"_id": bson.NewObjectID(), "tenantID": r.tenant, "taskID": k.ID, "reviewCommit": bson.M{"projectID": r.project, "sha": first, "noVerdictAt": r.now}})
	lost := r.coreKind(q, model.EventNoVerdict)
	require.Len(t, lost, 1)
	assert.Equal(t, first, lost[0].SHA, "the commit it lost")
	assert.Equal(t, of(pushed), lost[0].Heads, "and the head of now")

	found, err := r.events.Stuck(r.ctx, &orchestrator.StuckQuery{ProjectID: r.project, ProjectKey: "DEMO", At: r.now.Add(time.Minute)})
	require.NoError(t, err)
	var unreviewed []model.Head
	for _, e := range found {
		if e.Kind == model.EventUnreviewed && e.TaskKey == "DEMO-2" {
			unreviewed = e.Heads
		}
	}
	assert.Equal(t, of(pushed), unreviewed)
}

// Codex holds on a prompt of iamhero: Claude has to answer it, also after a word of Codex.
func TestWake_APromptThatCodexHolds(t *testing.T) {
	const claude, codex = "bob#s1", "bob#codex-1"
	for name, says := range map[string][]string{"Codex first": {codex, claude}, "Claude first": {claude}} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			task := r.put("DEMO-2", taskmodel.StatusInProgress, "", nil)
			at := r.now
			say := func(author string) string {
				at = at.Add(time.Minute)
				return r.comment(task, &taskmodel.Comment{CreatedAt: at, Type: taskmodel.CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: author, Body: "Agree, accept it"}).ID.Hex()
			}
			set := func(change bson.M) { r.change(task, change) }
			positions := func() []model.Event {
				return r.coreKind(coreQuery{since: at.Add(-time.Second), until: at.Add(time.Second)}, model.EventPosition)
			}
			waits := func(prompt string) {
				got := positions()
				require.NotEmpty(t, got)
				require.NotNil(t, got[0].Undecided)
				assert.Equal(t, prompt, got[0].Undecided.CommentID)
				assert.Equal(t, "iamhero", got[0].Undecided.By)
				assert.Equal(t, "Claude", got[0].Undecided.Waits)
			}
			prompt := say(taskmodel.ReviewLimitAuthor)
			set(bson.M{
				"status": taskmodel.StatusHold, "heldFrom": taskmodel.StatusInProgress,
				"heldBy":      taskmodel.HeldReason{Kind: taskmodel.HeldDecision, Ref: prompt, By: taskmodel.ModelCodex},
				"promptHolds": taskmodel.Prompts{prompt: taskmodel.ModelCodex},
			})
			waits(prompt)
			answered := func() {
				got := positions()
				require.Len(t, got, 1)
				assert.Nil(t, got[0].Undecided)
			}
			for _, author := range says {
				reply := say(author)
				if author != codex {
					answered()
					continue
				}
				now := at // recorded as agreed before that was refused
				set(bson.M{"questions": []taskmodel.Question{{
					ID: "Q1", Answer: "Accept", AnsweredAt: &now, AnsweredWith: taskmodel.AnswerAgreed, Positions: []taskmodel.Position{{CommentID: prompt}, {CommentID: reply}},
				}}})
				waits(prompt)
			}
			// The answer stays one when another hold takes the place of this one in heldBy.
			set(bson.M{"heldBy": taskmodel.HeldReason{Kind: taskmodel.HeldOther, Text: "a part"}})
			say(claude)
			answered()
		})
	}
}

// The third back in a row that names only new points says so; the second does
// not, nor does a task whose points stay open.
func TestWake_RoundsThatDoNotConverge(t *testing.T) {
	r := newHand(t)
	apart, same := r.put("DEMO-2", taskmodel.StatusInProgress, "", nil), r.put("DEMO-3", taskmodel.StatusInProgress, "", nil)
	at := r.now
	back := func(k *taskmodel.Task, points ...string) {
		at = at.Add(time.Second)
		rv := &taskmodel.Review{Verdict: taskmodel.ReviewBack}
		for _, p := range points {
			rv.Points = append(rv.Points, taskmodel.ReviewPoint{Likelihood: "now", Severity: "should", What: p})
		}
		r.comment(k, &taskmodel.Comment{CreatedAt: at, Review: rv})
	}
	rounds := func(since time.Time) map[string][]int {
		out := map[string][]int{}
		for _, e := range r.coreKind(coreQuery{since: since, until: at.Add(time.Second)}, model.EventVerdict) {
			out[e.TaskKey] = e.Rounds
		}
		return out
	}
	back(apart, "a", "b")
	back(apart, "c")
	back(same, "a")
	back(same, "a")
	got := rounds(r.now)
	assert.Len(t, got, 2)
	assert.Empty(t, got["DEMO-2"])
	since := at.Add(time.Millisecond)
	back(apart, "d", "e", "f")
	back(same, "a")
	got = rounds(since)
	assert.Equal(t, []int{2, 1, 3}, got["DEMO-2"])
	assert.Empty(t, got["DEMO-3"])
}

// A lost review is read by the time of its mark; of a closed task only one that ended
// after it was closed.
func TestWake_ALostReviewByTheTimeOfItsMark(t *testing.T) {
	r := newHand(t)
	lost := func(key string, at time.Time, change func(*taskmodel.Task)) {
		k := r.put(key, taskmodel.StatusReview, "", change)
		r.insert("agent_runs", bson.M{"_id": bson.NewObjectID(), "tenantID": r.tenant, "taskID": k.ID, "reason": "its computer went away",
			"reviewCommit": bson.M{"projectID": r.project, "sha": "a1b2c3d4", "noVerdictAt": at}})
	}
	closed := func(at time.Time) func(*taskmodel.Task) {
		return func(k *taskmodel.Task) {
			k.Status, k.StatusHistory = taskmodel.StatusDone, []taskmodel.StatusChange{{From: taskmodel.StatusReview, To: taskmodel.StatusDone, ChangedBy: "bob", ChangedAt: at}}
		}
	}
	lost("DEMO-2", r.now, nil)
	lost("DEMO-3", r.now.Add(-time.Hour), nil)
	lost("DEMO-4", r.now, closed(r.now.Add(-time.Minute*2)))
	lost("DEMO-5", r.now, closed(r.now.Add(time.Second*30)))
	got := r.coreKind(coreQuery{since: r.now.Add(-time.Minute), until: r.now.Add(time.Minute)}, model.EventNoVerdict)
	var keys []string
	for _, e := range got {
		keys = append(keys, e.TaskKey)
		assert.Equal(t, "its computer went away", e.Detail)
	}
	assert.ElementsMatch(t, []string{"DEMO-2", "DEMO-4"}, keys)
}
