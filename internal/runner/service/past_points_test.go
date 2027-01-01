package service

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// pastDesk is a store with one run, and the findings of earlier reviews.
type pastDesk struct {
	r     *model.Run
	found []task.PastPoint
	asked *task.PastQuery
	// meanwhile happens to the run during the lookup.
	meanwhile func()
}

// taskThat is the id of a task that gets the findings, or of one that does not.
func taskThat(gets bool) bson.ObjectID {
	for {
		if id := bson.NewObjectID(); model.GetsPast(id) == gets {
			return id
		}
	}
}

func pastSetup(t *testing.T, gets bool) (*Runs, *pastDesk, *model.Runner) {
	t.Helper()
	rn := &model.Runner{ID: bson.NewObjectID(), TenantID: "alice"}
	d := &pastDesk{found: []task.PastPoint{{
		TaskKey: "DEMO-2", SHA: "abcdef1234567", At: time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC),
		Point: taskmodel.ReviewPoint{Severity: "should", Where: "a.go:1", What: "the retry\nis lost", Fix: "keep it"},
	}}}
	d.r = &model.Run{ID: bson.NewObjectID(), TenantID: "alice", TaskID: taskThat(gets), RunnerID: &rn.ID, State: model.RunRunning, CommitReview: &model.CommitReview{SHA: "1234567", ProjectID: bson.NewObjectID()}}
	past := svcmocks.NewPastFinder(t)
	past.EXPECT().FindPastPoints(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, q *task.PastQuery) ([]task.PastPoint, error) {
		d.asked = q
		if d.meanwhile != nil {
			d.meanwhile()
		}
		return d.found, nil
	}).Maybe()
	s := &Runs{cfg: RunConfig{Runs: hasRun(t, d.r)}}
	s.SetPastPoints(past)
	return s, d, rn
}

func question() *proto.PastPointsRequest {
	return &proto.PastPointsRequest{Repo: "acme/shop", Files: []string{"a.go"}}
}

func TestPastPoints_AskedTwice(t *testing.T) {
	s, d, rn := pastSetup(t, true)
	for range 2 {
		got, err := s.PastPoints(t.Context(), rn, d.r.ID.Hex(), question())
		require.NoError(t, err)
		assert.Equal(t, &proto.PastPointsReply{Points: []string{"DEMO-2 at abcdef12 (2026-12-24): [should] a.go:1: the retry is lost -> keep it"}, Found: 1}, got)
	}
	assert.Equal(t, &task.PastQuery{ProjectID: d.r.CommitReview.ProjectID, NotTask: d.r.TaskID, Repo: "acme/shop", Files: []string{"a.go"}, Limit: maxPastPoints}, d.asked)
}

func TestPastPoints_TheOtherHalfIsCountedOnly(t *testing.T) {
	s, d, rn := pastSetup(t, false)
	got, err := s.PastPoints(t.Context(), rn, d.r.ID.Hex(), question())
	require.NoError(t, err)
	assert.Equal(t, &proto.PastPointsReply{Found: 1}, got)

	n := 0
	for range 1000 {
		if model.GetsPast(bson.NewObjectID()) {
			n++
		}
	}
	assert.InDelta(t, 500, n, 120)
}

// The run changes hands after the first look at its lease.
func TestPastPoints_TheLeaseEndsDuringTheLookup(t *testing.T) {
	other := bson.NewObjectID()
	for name, change := range map[string]func(*model.Run){
		"queued again":              func(r *model.Run) { r.RunnerID, r.State = nil, model.RunQueued },
		"with another runner":       func(r *model.Run) { r.RunnerID = &other },
		"a new lease of the runner": func(r *model.Run) { r.LeaseEpoch++ },
		"over":                      func(r *model.Run) { r.State = model.RunFailed },
	} {
		s, d, rn := pastSetup(t, true)
		d.meanwhile = func() { change(d.r) }
		got, err := s.PastPoints(t.Context(), rn, d.r.ID.Hex(), question())
		require.Error(t, err, name)
		assert.Nil(t, got, name)
	}
}

func TestPastPoints_Valid(t *testing.T) {
	for _, p := range []model.PastPoints{{}, {Found: 2}, {Found: 2, Given: 2}, {Failed: true}} {
		assert.True(t, p.Valid(), p)
	}
	for _, p := range []model.PastPoints{{Given: 1}, {Found: 1, Given: -1}, {Found: -1, Given: -1}, {Found: 1, Failed: true}} {
		assert.False(t, p.Valid(), p)
	}
}

func TestPastPoints_NotItsRun(t *testing.T) {
	other := bson.NewObjectID()
	for name, change := range map[string]func(*model.Run){
		"of another runner":    func(r *model.Run) { r.RunnerID = &other },
		"over":                 func(r *model.Run) { r.State = model.RunFailed },
		"works on a task":      func(r *model.Run) { r.CommitReview = nil },
		"answers a decision":   func(r *model.Run) { r.CommitReview.SHA = "" },
		"leased another time":  func(r *model.Run) { r.LeaseEpoch = 2 },
		"never taken by a run": func(r *model.Run) { r.RunnerID = nil },
	} {
		s, d, rn := pastSetup(t, true)
		change(d.r)
		_, err := s.PastPoints(t.Context(), rn, d.r.ID.Hex(), question())
		require.Error(t, err, name)
		assert.Nil(t, d.asked, name)
	}
	s, _, rn := pastSetup(t, true)
	_, err := s.PastPoints(t.Context(), rn, "DEMO-1", question())
	require.ErrorIs(t, err, runner.ErrRunNotFound)
}

func TestPastLines_WithinTheSize(t *testing.T) {
	long := task.PastPoint{TaskKey: "DEMO-2", Point: taskmodel.ReviewPoint{Severity: "nit", What: strings.Repeat("є", 1000)}}
	found := make([]task.PastPoint, maxPastPoints)
	for i := range found {
		found[i] = long
	}
	got := pastLines(found)
	require.NotEmpty(t, got)
	assert.Less(t, len(got), maxPastPoints)
	assert.LessOrEqual(t, len(strings.Join(got, "")), maxPastBytes)
	for _, line := range got {
		assert.True(t, utf8.ValidString(line), "cut inside a character")
	}
}
