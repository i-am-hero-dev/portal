package mcpserver_test

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

func rrNit(what string) map[string]any {
	return map[string]any{"likelihood": "sometimes", "severity": "nit", "where": "a.md:1", "what": what}
}

// An ok beside a blocker or an open should, and a back of nits alone, are refused with
// nothing stored and the review going on; the corrected verdict is taken.
func TestReviewTask_AVerdictThatContradictsItsPoints(t *testing.T) {
	open := rrPoint("should", "no test")
	open["unfixed"] = true
	ok := &taskmodel.Comment{AuthorID: "tok#codex-1", Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: rrSHA}}
	for name, tc := range map[string]struct {
		said    []*taskmodel.Comment
		args    map[string]any
		refused string
	}{
		"an ok with a blocker":        {nil, rrVerdict("ok", nil, rrPoint("blocker", "it deletes the file")), "post a back with it"},
		"an ok with an open should":   {nil, rrVerdict("ok", nil, open), "post a back with it"},
		"a back of nits":              {nil, rrVerdict("back", nil, rrNit("an old name"), rrNit("a typo")), "post an ok with the nits in points, or in follow_ups"},
		"a back of nits beside an ok": {[]*taskmodel.Comment{ok}, rrVerdict("back", nil, rrNit("a typo")), "a back needs a blocker or should point"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			r.said = tc.said
			tc.args["review_id"] = r.holds(rrSHA, "")
			assert.Contains(t, r.serve().refused("review_task", tc.args), tc.refused)
			assert.Empty(t, r.stored)
		})
	}
}

// Lost data is never a new case. An ordinary one is filed as a follow-up, also a blocker
// that production hits now, and the back is taken as an ok; a back of another reviewer stands.
func TestReviewTask_NewCasesAreAnOK(t *testing.T) {
	newCase := rrPoint("blocker", "New case: a push between two reads")
	newCase["new_case"] = true
	lost := rrPoint("blocker", "it deletes the file")
	lost["new_case"], lost["harm"] = true, taskmodel.HarmDataLoss

	r := newRoundRig(t)
	assert.Contains(t, r.serve().refused("review_task", rrVerdict("back", nil, lost)), "is no new case")

	for name, sentBack := range map[string]bool{"nothing before": false, "a back of another reviewer": true} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			if sentBack {
				r.said = []*taskmodel.Comment{rrBack(rrSHA, "the empty name")}
			}
			follow := mcpmocks.NewFollowUps(t)
			r.cfg.FollowUps = follow
			follow.EXPECT().File(mock.Anything, mock.Anything, rrSHA, mock.MatchedBy(func(p []taskmodel.ReviewPoint) bool {
				return len(p) == 1 && strings.Contains(p[0].What, "a push between two reads")
			})).Return("WORK-2", nil).Once()
			id := r.holds(rrSHA, "")
			r.stores()
			if sentBack { // beside the back it is a record and names no commit
				r.handoffs.EXPECT().EndReview(mock.Anything, r.work.ID.Hex(), id).Return(nil).Once()
			} else {
				r.ends(id)
				r.namesCommit(rrSHA)
			}
			out := r.serve().must("review_task", rrVerdict("back", map[string]any{"review_id": id}, newCase))
			assert.Contains(t, out, "it is taken as an ok")
			assert.Contains(t, out, `"follow_up_task":"WORK-2"`)
			assert.Equal(t, sentBack, strings.Contains(out, "The back of another reviewer stands"), out)
			require.Len(t, r.stored, 1)
			assert.Equal(t, taskmodel.ReviewOK, r.stored[0].Verdict)
			assert.Empty(t, r.stored[0].Points)
			assert.Len(t, r.stored[0].FollowUps, 1)
		})
	}
}

// Another reviewer gave an ok on the commit: that was the first review, so a should sends
// nothing back, while a blocker does.
func TestReviewTask_ASecondReviewerOfAnAcceptedCommit(t *testing.T) {
	for severity, refused := range map[string]bool{"should": true, "blocker": false} {
		t.Run(severity, func(t *testing.T) {
			r := newRoundRig(t)
			r.said = []*taskmodel.Comment{{AuthorID: "tok#codex-1", Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: rrSHA}}}
			id := r.holds(rrSHA, "")
			args := rrVerdict("back", map[string]any{"review_id": id}, rrPoint(severity, "no test for the empty name"))
			if refused {
				assert.Contains(t, r.serve().refused("review_task", args), "only a blocker sends it back")
				assert.Empty(t, r.stored)
				return
			}
			r.stores()
			r.ends(id)
			r.namesCommit(rrSHA)
			r.updates(r.work, func(in *task.UpdateInput) bool { return *in.Status == taskmodel.StatusInProgress }, nil)
			r.serve().must("review_task", args)
			assert.Equal(t, taskmodel.ReviewBack, r.stored[0].Verdict)
		})
	}
}

// Follow-ups are filed before the verdict is stored, so there is no task without its
// verdict and no verdict without its findings.
func TestReviewTask_FollowUpsAreFiledFirst(t *testing.T) {
	later := []map[string]any{rrPoint("should", "a rare order")}
	lost := rrPoint("blocker", "it deletes the file")
	lost["harm"] = taskmodel.HarmDataLoss
	long := make([]map[string]any, 20)
	for i := range long {
		long[i] = rrPoint("should", strings.Repeat("x", 490)+strconv.Itoa(i))
	}
	for name, tc := range map[string]struct {
		followUps []map[string]any
		files     error
		noService bool
		refused   string
	}{
		"lost data is no follow-up": {[]map[string]any{lost}, nil, false, "never a follow-up"},
		"too long together":         {long, nil, false, "too long together"},
		"filing fails":              {later, errors.New("the lock is held"), false, "the lock is held"},
		"nobody files them":         {later, nil, true, "follow_ups are not available"},
		"filed":                     {later, nil, false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			if !tc.noService {
				follow := mcpmocks.NewFollowUps(t)
				r.cfg.FollowUps = follow
				if tc.files != nil || tc.refused == "" {
					follow.EXPECT().File(mock.Anything, mock.Anything, "", mock.Anything).Return("WORK-2", tc.files).Once()
				}
			}
			if tc.refused == "" {
				r.stores()
			}
			r.serve()
			args := rrVerdict("ok", map[string]any{"follow_ups": tc.followUps})
			if tc.refused != "" {
				assert.Contains(t, r.refused("review_task", args), tc.refused)
				assert.Empty(t, r.stored)
				return
			}
			assert.Contains(t, r.must("review_task", args), `"follow_up_task":"WORK-2"`)
			assert.Equal(t, "WORK-2", r.stored[0].FollowUpTask)
		})
	}
}

// Nits stay in the verdict: alone they make no task, beside another finding they are not in it.
func TestReviewTask_NitsMakeNoTask(t *testing.T) {
	nit, work := rrPoint("nit", "small typo"), rrPoint("should", "no test")
	for name, tc := range map[string]struct {
		followUps []map[string]any
		filed     bool
	}{
		"nits alone":           {[]map[string]any{nit}, false},
		"beside another point": {[]map[string]any{work, nit}, true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			follow := mcpmocks.NewFollowUps(t)
			r.cfg.FollowUps = follow
			if tc.filed {
				onlyWork := func(points []taskmodel.ReviewPoint) bool { return len(points) == 1 && points[0].What == "no test" }
				follow.EXPECT().File(mock.Anything, mock.Anything, "", mock.MatchedBy(onlyWork)).Return("WORK-2", nil).Once()
			}
			r.stores()
			out := r.serve().must("review_task", rrVerdict("ok", map[string]any{"follow_ups": tc.followUps}))
			assert.Equal(t, tc.filed, strings.Contains(out, `"follow_up_task"`), out)
			require.Len(t, r.stored, 1)
			assert.Len(t, r.stored[0].FollowUps, len(tc.followUps))
			assert.Contains(t, r.stored[0].Markdown(), "small typo")
		})
	}
}

// The verdict is stored with the commit that was asked for, which gives it its repo, and with
// the file of each finding, so that later reviews of that file get it by both.
func TestReviewTask_StoresTheCommitAndTheFile(t *testing.T) {
	r := newRoundRig(t)
	id := r.holds(rrSHA, "")
	r.work.ReviewHold.Again = "the day is over"
	r.stores()
	r.ends(id)
	r.namesCommit(rrSHA)
	r.updates(r.work, func(in *task.UpdateInput) bool { return in.SentBackAt == rrSHA }, nil)
	point := rrPoint("should", "it is lost")
	point["where"] = "dir/b c.go:1"
	r.serve().must("review_task", rrVerdict("back", map[string]any{"review_id": id}, point))
	require.Len(t, r.stored, 1)
	assert.Equal(t, rrSHA, r.stored[0].AskedSHA)
	assert.Equal(t, "dir/b c.go", r.stored[0].Points[0].Path)
	assert.Equal(t, "the day is over", r.stored[0].Again, "kept with the verdict")
}
