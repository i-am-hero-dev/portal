//go:build integration

package storage_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// The names of tasks are read without their texts, of this tenant and not deleted.
func TestNamesByKeysAndIDs(t *testing.T) {
	t.Parallel()
	store := storage.NewMongoStorage(dockermongo.SharedSession(t, "test_names"), zap.NewNop())
	alice, bob := tenant.Set(context.Background(), "alice"), tenant.Set(context.Background(), "bob")
	project, gone := bson.NewObjectID(), time.Now()
	add := func(ctx context.Context, tenantID, key string, deleted *time.Time) bson.ObjectID {
		tk := &model.Task{TenantID: tenantID, Key: key, ProjectID: project, Title: "text", DeletedAt: deleted}
		require.NoError(t, store.Create(ctx, tk))
		return tk.ID
	}
	ids := []bson.ObjectID{add(alice, "alice", "DEMO-1", nil), add(alice, "alice", "DEMO-2", &gone), add(bob, "bob", "DEMO-1", nil)}
	add(alice, "alice", "DEMO-3", nil)

	for _, read := range []func() ([]*model.Task, error){
		func() ([]*model.Task, error) { return store.NamesByKeys(alice, []string{"DEMO-1", "DEMO-2"}) },
		func() ([]*model.Task, error) { return store.NamesByIDs(alice, ids) },
	} {
		got, err := read()
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, []any{ids[0], "DEMO-1", project, ""}, []any{got[0].ID, got[0].Key, got[0].ProjectID, got[0].Title})
	}
}

// What the release reads of reviews and hand-overs: of this tenant, not deleted and not
// brought along by a merge of tasks.
func TestVerdictsAndHandOversForTheRelease(t *testing.T) {
	t.Parallel()
	store := storage.NewCommentMongoStorage(dockermongo.SharedSession(t, "test_release_reads"), zap.NewNop())
	alice, bob := tenant.Set(context.Background(), "alice"), tenant.Set(context.Background(), "bob")
	require.NoError(t, store.EnsureIndexes(alice))
	task, other, gone := bson.NewObjectID(), bson.NewObjectID(), time.Now()
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	store.SetTimeFn(func() time.Time { clock = clock.Add(time.Second); return clock })
	add := func(ctx context.Context, tenantID string, on bson.ObjectID, c *model.Comment) *model.Comment {
		t.Helper()
		c.TenantID, c.TaskID = tenantID, on
		require.NoError(t, store.Create(ctx, c))
		return c
	}
	review := func(r model.Review) *model.Comment { return &model.Comment{Type: model.CommentReview, Review: &r} }
	report := func(state string, commits ...string) *model.Comment {
		r := &model.Report{State: state}
		for _, sha := range commits {
			r.Commits = append(r.Commits, model.CommitRef{SHA: sha})
		}
		return &model.Comment{Type: model.CommentReport, Report: r}
	}
	sha := func(l string) string { return strings.Repeat(l, 40) }

	none, err := store.LastHandOver(alice, task)
	require.NoError(t, err)
	assert.Nil(t, none)
	bare := add(alice, "alice", task, report(model.ReportReadyForReview))
	got, err := store.LastHandOver(alice, task)
	require.NoError(t, err)
	assert.Equal(t, bare.ID, got.ID, "one without commits when there is no other")
	named := add(alice, "alice", task, report(model.ReportReadyForReview, sha("a")))
	add(alice, "alice", task, report(model.ReportReadyForReview))
	add(alice, "alice", task, report(model.ReportWorking, sha("f")))
	add(bob, "bob", task, report(model.ReportReadyForReview, sha("b")))
	merged, deleted := report(model.ReportReadyForReview, sha("d")), report(model.ReportReadyForReview, sha("e"))
	merged.MergedFrom, deleted.DeletedAt = "DEMO-9", &gone
	add(alice, "alice", task, merged)
	add(alice, "alice", task, deleted)
	got, err = store.LastHandOver(alice, task)
	require.NoError(t, err)
	assert.Equal(t, named.ID, got.ID, "the newest that named commits")
	assert.Equal(t, named.Report.Commits, got.Report.Commits, "the commits are read")
	all, err := store.HandedOver(alice, []bson.ObjectID{task, other})
	require.NoError(t, err)
	require.Len(t, all, 3)
	commits := map[bson.ObjectID][]model.CommitRef{}
	for _, c := range all {
		assert.Equal(t, task, c.TaskID)
		if len(c.Report.Commits) > 0 {
			commits[c.ID] = c.Report.Commits
		}
	}
	assert.Equal(t, map[bson.ObjectID][]model.CommitRef{named.ID: named.Report.Commits}, commits)

	plain := add(alice, "alice", task, review(model.Review{Verdict: model.ReviewOK, SHA: "aaaaaaa"}))
	alone := add(alice, "alice", other, review(model.Review{Verdict: model.ReviewOK, About: sha("c"), Foreign: true}))
	from, del := review(model.Review{Verdict: model.ReviewBack, SHA: sha("9")}), review(model.Review{Verdict: model.ReviewBack, SHA: sha("9")})
	from.MergedFrom, del.DeletedAt = "DEMO-9", &gone
	add(alice, "alice", task, from)
	add(alice, "alice", task, del)
	add(bob, "bob", task, review(model.Review{Verdict: model.ReviewOK, SHA: sha("9")}))
	ids := func(found []*model.Comment, err error) (out []bson.ObjectID) {
		t.Helper()
		require.NoError(t, err)
		for _, c := range found {
			out = append(out, c.ID)
		}
		return out
	}
	both := []bson.ObjectID{task, other}
	assert.Equal(t, []bson.ObjectID{plain.ID}, ids(store.Verdicts(alice, both)), "a commit that is not work of the task is left out")
	assert.Equal(t, []bson.ObjectID{alone.ID}, ids(store.CommitVerdicts(alice, both)))

	reviewed, err := store.ReviewedAt(alice, []string{sha("a"), sha("c"), sha("9")}, clock.Add(-time.Hour))
	require.NoError(t, err)
	assert.ElementsMatch(t, []bson.ObjectID{task, other}, reviewed, "by 7 digits or more, also about a commit alone")
	reviewed, err = store.ReviewedAt(alice, []string{sha("9")}, clock.Add(-time.Hour))
	require.NoError(t, err)
	assert.Empty(t, reviewed, "only deleted, merged and another tenant's")
	reviewed, err = store.ReviewedAt(alice, []string{sha("a")}, plain.CreatedAt.Add(time.Millisecond))
	require.NoError(t, err)
	assert.Empty(t, reviewed, "given before")
}

// HandedOver gives what a rule about reports needs: the state, the commits and the order.
func TestHandedOver_TellsTheNewestReport(t *testing.T) {
	t.Parallel()
	store := storage.NewCommentMongoStorage(dockermongo.SharedSession(t, "test_report_reads"), zap.NewNop())
	alice := tenant.Set(context.Background(), "alice")
	require.NoError(t, store.EnsureIndexes(alice))
	task, clock := bson.NewObjectID(), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	store.SetTimeFn(func() time.Time { clock = clock.Add(time.Second); return clock })
	var last *model.Comment
	for range 2 {
		last = &model.Comment{TenantID: "alice", TaskID: task, Type: model.CommentReport, Report: &model.Report{State: model.ReportReadyForReview}}
		require.NoError(t, store.Create(alice, last))
	}

	got, err := store.HandedOver(alice, []bson.ObjectID{task})
	require.NoError(t, err)
	require.NotNil(t, model.ReportToReview(got))
	assert.Equal(t, last.ID, model.ReportToReview(got).ID)
}
