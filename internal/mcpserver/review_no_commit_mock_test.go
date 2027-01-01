package mcpserver_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

// handedOver are the hand-overs of a task, oldest first: noCode of each.
func handedOver(noCode ...bool) (out []*taskmodel.Comment) {
	at := utc.Now().Add(-time.Hour)
	for i, none := range noCode {
		out = append(out, &taskmodel.Comment{CreatedAt: at.Add(time.Duration(i) * time.Minute), Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview, NoCode: none}})
	}
	return out
}

// An ok without a review names no commit: a project that works through pull requests
// takes it only for work without code.
func TestReview_AnOKOfNoCommit(t *testing.T) {
	t.Parallel()
	const used, unused = "used", "not used"
	of := func(branch, state string) *deliverymodel.Delivery {
		return &deliverymodel.Delivery{TaskKey: "WORK-1", PRs: []deliverymodel.PR{{Repo: "acme/shop", Number: 7, State: state, Branch: branch, HeadSHA: rvSHA}}}
	}
	pull := func(state string) *deliverymodel.Delivery { return of("hero/WORK-1", state) }
	for name, c := range map[string]struct {
		verdict string
		rec     *deliverymodel.Delivery
		project string // "" = the record of the task answers already
		said    []*taskmodel.Comment
		refused bool
	}{
		"the pull request is open":              {verdict: "ok", rec: pull(deliverymodel.PROpen), said: handedOver(true), refused: true},
		"the pull request is merged":            {verdict: "ok", rec: pull(deliverymodel.PRMerged), said: handedOver(true), refused: true},
		"the pull request is closed":            {verdict: "ok", rec: pull(deliverymodel.PRClosed), said: handedOver(false), refused: true},
		"closed, and no code in the end":        {verdict: "ok", rec: pull(deliverymodel.PRClosed), said: handedOver(false, true)},
		"no code, one of another task names it": {verdict: "ok", rec: of("hero/WORK-2", deliverymodel.PROpen), said: handedOver(true)},
		"no delivery yet":                       {verdict: "ok", project: used, refused: true},
		"handed over with code":                 {verdict: "ok", project: used, said: handedOver(false), refused: true},
		"no code first, then code":              {verdict: "ok", project: used, said: handedOver(true, false), refused: true},
		"no code, nobody asks about the repos":  {verdict: "ok", said: handedOver(false, true)},
		"a project without pull requests":       {verdict: "ok", project: unused},
		"a back":                                {verdict: "back", rec: pull(deliverymodel.PROpen)},
		"only commits, in a project with them":  {verdict: "ok", project: used, rec: &deliverymodel.Delivery{Commits: []deliverymodel.Commit{{SHA: "a1"}}}, refused: true},
	} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			v.said = c.said
			v.delivery(c.rec, delivery.Belongs{})
			pulls := mocks.NewPullRequests(t)
			if c.project != "" {
				pulls.EXPECT().Used(mock.Anything, v.work.ProjectID).Return(c.project == used, nil).Once()
			}
			v.serve(func(s *mcpserver.Server) { s.WithPullRequests(pulls) })
			if c.refused { // the rig expects no stored verdict
				text := v.refused("review_task", v.verdict("", c.verdict))
				assert.Contains(t, text, "start_review with the sha")
				assert.Contains(t, text, "with no_code true")
				assert.Contains(t, text, "Nothing was stored")
				return
			}
			v.stores()
			if c.verdict == "back" {
				v.sentBack()
			}
			v.must("review_task", v.verdict("", c.verdict))
		})
	}
}

func TestReview_AnOKOfNoCommitInAProjectThatCannotBeRead(t *testing.T) {
	v := newRVRig(t)
	v.delivery(nil, delivery.Belongs{})
	pulls := mocks.NewPullRequests(t)
	pulls.EXPECT().Used(mock.Anything, v.work.ProjectID).Return(false, errors.New("the database is away")).Once()
	v.serve(func(s *mcpserver.Server) { s.WithPullRequests(pulls) })
	v.refused("review_task", v.verdict("", "ok"))
}

// A session that was asked for a review once and says ok again, with no id, answers none.
func TestReview_AnOKAfterTheAskedReviewIsOver(t *testing.T) {
	v := newRVRig(t)
	v.asCodex()
	rec, _ := v.rvRecord(tasktier.HoldsBoth)
	rec.Stale = true
	v.asked(rec)
	v.delivery(&deliverymodel.Delivery{PRs: []deliverymodel.PR{{Repo: "acme/app", Number: 7, State: deliverymodel.PROpen}}}, delivery.Belongs{})
	args := v.verdict("", "ok")
	args["session_id"] = "0199-ab"
	assert.Contains(t, v.serve().refused("review_task", args), "needs its review_id")
}
