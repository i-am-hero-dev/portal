//go:build integration

package storage_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

var firstCommit, fixCommit = strings.Repeat("a", 40), handSHA

// written stores that the session held the task and reported the commit in that time.
func (r *handRig) written(k *taskmodel.Task, session, sha string, from time.Time) {
	r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": session, "taskID": k.ID, "from": from, "to": from.Add(10 * time.Minute)})
	r.insert("task_comments", &taskmodel.Comment{ID: bson.NewObjectID(), TenantID: r.tenant, TaskID: k.ID, CreatedAt: from.Add(9 * time.Minute), Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview, Commits: []taskmodel.CommitRef{{SHA: sha[:9]}}}})
}

func (r *handRig) verdict(k *taskmodel.Task, verdict, sha string, at time.Time) {
	r.comment(k, &taskmodel.Comment{CreatedAt: at, Review: &taskmodel.Review{Verdict: verdict, SHA: sha}})
}

func (r *handRig) todo(key, status string) *taskmodel.Task {
	return r.put(key, status, taskmodel.PriorityMedium, nil)
}

// Only a session that is tied to the hand-over of the reviewed commit is its author.
func TestBacks_WhoHandedItOver(t *testing.T) {
	s := newHand(t)
	now := s.now.Truncate(time.Millisecond)
	at := now.Add(-2 * time.Hour) // of the hand-over
	s.open("left", nil)
	s.open("wrote", bson.M{"mcpCallers": []string{"tok#7-100-5", "tok#7-200-5"}})
	s.open("after-clear", bson.M{"mcpCallers": []string{"tok#7-200-5"}})
	s.open("codex-0199", nil)
	s.open("cleared", bson.M{"mcpCallers": []string{"tok#7-300-5"}})
	s.open("opened-later", bson.M{"mcpCallers": []string{"tok#7-300-5"}, "createdAt": now.Add(-time.Hour)})
	type held struct {
		session  string
		from, to time.Duration // from the hand-over, to 0: still
	}
	ready := func(by, sha string) *taskmodel.Comment {
		return &taskmodel.Comment{AuthorID: by, CreatedAt: at, Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview, Commits: []taskmodel.CommitRef{{SHA: sha}}}}
	}
	progress := ready("tok#7-100-5", fixCommit)
	progress.Report.State = taskmodel.ReportWorking
	later := ready("tok#codex-0199", firstCommit)
	later.CreatedAt = at.Add(time.Minute)
	cases := []struct {
		name, want string
		said       []*taskmodel.Comment
		held       []held
	}{
		{"the one before left 2 minutes ago", "", []*taskmodel.Comment{ready("tok#9-9-9", fixCommit)}, []held{{"left", -time.Hour, -2 * time.Minute}}},
		{"the one before left, the reporter is known", "wrote", []*taskmodel.Comment{ready("tok#7-100-5", fixCommit)}, []held{{"left", -time.Hour, -2 * time.Minute}}},
		{"another one holds it, the reporter is known", "wrote", []*taskmodel.Comment{ready("tok#7-100-5", fixCommit)}, []held{{"left", -time.Hour, 0}}},
		{"named by its session id", "codex-0199", []*taskmodel.Comment{ready("tok#codex-0199", fixCommit)}, nil},
		{"one process, two sessions, one holds it", "after-clear", []*taskmodel.Comment{ready("tok#7-200-5", fixCommit)}, []held{{"wrote", -time.Hour, -30 * time.Minute}, {"after-clear", -20 * time.Minute, time.Minute}, {"left", -time.Hour, 0}}},
		{"one process, one left 2 minutes ago, the other has no interval", "", []*taskmodel.Comment{ready("tok#7-200-5", fixCommit)}, []held{{"wrote", -time.Hour, -2 * time.Minute}}},
		{"one process, both held it", "", []*taskmodel.Comment{ready("tok#7-200-5", fixCommit)}, []held{{"wrote", -time.Hour, 0}, {"after-clear", -20 * time.Minute, 0}}},
		{"one process, the other session came later", "cleared", []*taskmodel.Comment{ready("tok#7-300-5", fixCommit)}, nil},
		{"one process, nobody held it", "", []*taskmodel.Comment{ready("tok#7-200-5", fixCommit)}, nil},
		{"a person reported, one held it", "left", []*taskmodel.Comment{ready("alice", fixCommit)}, []held{{"left", -time.Hour, 0}}},
		{"a person reported, two held it", "", []*taskmodel.Comment{ready("alice", fixCommit)}, []held{{"left", -time.Hour, 0}, {"wrote", -time.Hour, time.Minute}}},
		{"another commit was handed over", "", []*taskmodel.Comment{ready("tok#7-100-5", firstCommit)}, []held{{"wrote", -time.Hour, 0}}},
		{"only a progress report names it", "", []*taskmodel.Comment{progress}, []held{{"wrote", -time.Hour, 0}}},
		{"another commit was handed over after it", "wrote", []*taskmodel.Comment{ready("tok#7-100-5", fixCommit), later}, nil},
	}
	ids, want := make([]bson.ObjectID, 0, len(cases)), map[bson.ObjectID]string{}
	for i, tc := range cases {
		k := s.todo(fmt.Sprintf("DEMO-%d", 70+i), taskmodel.StatusTodo)
		for _, c := range tc.said {
			row := *c
			row.ID, row.TenantID, row.TaskID = bson.NewObjectIDFromTimestamp(c.CreatedAt), s.tenant, k.ID
			s.insert("task_comments", &row)
		}
		for _, h := range tc.held {
			row := bson.M{"tenantID": s.tenant, "sessionID": h.session, "taskID": k.ID, "from": at.Add(h.from)}
			if h.to != 0 {
				row["to"] = at.Add(h.to)
			}
			s.insert("agent_session_tasks", row)
		}
		s.verdict(k, taskmodel.ReviewBack, fixCommit, now.Add(-time.Hour))
		ids = append(ids, k.ID)
		want[k.ID] = tc.want
	}
	got, err := s.events.Backs(s.ctx, ids, []string{"left", "wrote", "after-clear", "codex-0199", "cleared", "opened-later"}, now)
	require.NoError(t, err)
	for i, tc := range cases {
		author := ""
		if b := got[ids[i]]; b != nil {
			author = b.SessionID
		}
		assert.Equal(t, want[ids[i]], author, tc.name)
	}
}

// A verdict that names no commit is about the newest hand-over, whatever was reported
// since; one that takes an ok back is about the commit of that ok.
func TestBacks_AVerdictWithoutACommit(t *testing.T) {
	s := newHand(t)
	now := s.now.Truncate(time.Millisecond)
	s.open("codex-a", nil)
	s.open("codex-b", nil)
	for name, tc := range map[string]struct {
		review taskmodel.Review
		want   string
	}{
		"no commit":         {taskmodel.Review{Verdict: taskmodel.ReviewBack}, "codex-b"},
		"takes back the ok": {taskmodel.Review{Verdict: taskmodel.ReviewBack, TakesBack: firstCommit}, "codex-a"},
	} {
		t.Run(name, func(t *testing.T) {
			k := s.todo("DEMO-"+bson.NewObjectID().Hex()[18:], taskmodel.StatusTodo)
			say := func(ago time.Duration, c *taskmodel.Comment) {
				c.CreatedAt = now.Add(-ago)
				c.ID, c.TenantID, c.TaskID = bson.NewObjectIDFromTimestamp(c.CreatedAt), s.tenant, k.ID
				s.insert("task_comments", c)
			}
			report := func(by, state, sha string) *taskmodel.Comment {
				return &taskmodel.Comment{AuthorID: "tok#" + by, Report: &taskmodel.Report{State: state, Commits: []taskmodel.CommitRef{{SHA: sha}}}}
			}
			say(5*time.Hour, report("codex-a", taskmodel.ReportReadyForReview, firstCommit))
			say(4*time.Hour, report("codex-b", taskmodel.ReportReadyForReview, fixCommit))
			say(3*time.Hour, report("codex-a", taskmodel.ReportWorking, firstCommit))
			say(time.Hour, &taskmodel.Comment{Review: &tc.review})
			got, err := s.events.Backs(s.ctx, []bson.ObjectID{k.ID}, nil, now)
			require.NoError(t, err)
			require.NotNil(t, got[k.ID])
			assert.Equal(t, tc.want, got[k.ID].SessionID)
		})
	}
}
