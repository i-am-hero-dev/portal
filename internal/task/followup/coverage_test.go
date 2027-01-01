package followup

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
)

func coveragePair() (model.Task, model.Task) {
	a := model.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), TenantID: "alice", Key: "DEMO-1"}
	b := a
	b.ID, b.Key, b.Status = bson.NewObjectID(), "DEMO-2", model.StatusHold
	return a, b
}

func TestCoverageMixed(t *testing.T) {
	a, b := coveragePair()
	before := b
	r := model.Review{FollowUps: []model.ReviewPoint{
		{Severity: model.SeverityNit, What: "typo"},
		{Severity: model.SeverityShould, CoveredBy: b.Key, What: "same issue"},
		{Severity: model.SeverityShould, What: "possibly related to DEMO-2"},
	}}
	require.NoError(t, Resolve(t.Context(), &a, &r, func(context.Context, []string) ([]*model.Task, error) { return []*model.Task{&b}, nil }, false, nil))
	require.Equal(t, before, b)
	require.Equal(t, []model.ReviewPoint{r.FollowUps[2]}, r.ToFile(0))
	require.Equal(t, b.Key, r.FollowUps[1].Destination)
	r.MarkFiled("DEMO-3")
	require.NoError(t, Resolve(t.Context(), &a, &r, nil, false, nil))
	require.Empty(t, r.ToFile(0))
	require.Equal(t, "DEMO-3", r.FollowUps[2].Destination)
	require.Equal(t, "DEMO-3", r.FollowUpTask)
	require.Empty(t, r.FollowUps[0].Destination)
}

func TestCoverageClosed(t *testing.T) {
	a, b := coveragePair()
	at := time.Unix(100, 0)
	b.StatusHistory = []model.StatusChange{{ChangedAt: at}}
	for _, tc := range []struct {
		status  string
		start   time.Time
		covered bool
	}{
		{model.StatusDone, at.Add(-time.Second), true}, {model.StatusDone, at, false}, {model.StatusDone, at.Add(time.Second), false}, {model.StatusDone, time.Time{}, false}, {model.StatusCancelled, at.Add(-time.Second), false},
	} {
		b.Status = tc.status
		r := model.Review{StartedAt: tc.start, FollowUps: []model.ReviewPoint{{Severity: model.SeverityShould, CoveredBy: b.Key}}}
		require.NoError(t, Resolve(t.Context(), &a, &r, func(context.Context, []string) ([]*model.Task, error) { return []*model.Task{&b}, nil }, false, nil))
		require.Equal(t, tc.covered, len(r.ToFile(0)) == 0)
		if !tc.covered {
			require.Contains(t, r.FollowUps[0].Text(), "again after DEMO-2")
		}
	}
}

func TestCoverageInvalid(t *testing.T) {
	a, b := coveragePair()
	foreign, other := b, b
	foreign.TenantID = "bob"
	other.ProjectID = bson.NewObjectID()
	for _, bad := range []*model.Task{&foreign, &other, &a, nil} {
		key := a.Key
		if bad != nil {
			key = bad.Key
		}
		find := func(context.Context, []string) ([]*model.Task, error) {
			if bad == nil {
				return nil, nil
			}
			return []*model.Task{bad}, nil
		}
		r := model.Review{FollowUps: []model.ReviewPoint{{Severity: model.SeverityShould, CoveredBy: key}}}
		require.ErrorContains(t, Resolve(t.Context(), &a, &r, find, false, nil), "covered_by must name another task")
		require.NoError(t, Resolve(t.Context(), &a, &r, find, true, zap.NewNop()))
		require.Empty(t, r.FollowUps[0].CoveredBy)
		require.Len(t, r.ToFile(0), 1)
	}
	fail := errors.New("timeout")
	r := model.Review{FollowUps: []model.ReviewPoint{{CoveredBy: b.Key}}}
	require.ErrorIs(t, Resolve(t.Context(), &a, &r, func(context.Context, []string) ([]*model.Task, error) { return nil, fail }, true, nil), fail)
}

func TestCoverageProtectsCollector(t *testing.T) {
	m, src := &mem{}, reviewed()
	first := file(t, m, src, typo)
	before := m.tasks[0].Description
	ctx := Protect(t.Context(), &model.Review{FollowUps: []model.ReviewPoint{{CoveredBy: first}}})
	next, err := New(m, m, free{}, "https://hub.test/").File(ctx, src, "a1b2c3d4", []model.ReviewPoint{noTest})
	require.NoError(t, err)
	require.NotEqual(t, first, next)
	require.Equal(t, before, m.tasks[0].Description)
}
