package mcpserver_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// deliveries puts the delivery record rec of WORK-1 behind the tools; GitHub agrees with
// it and every commit is the task's own, unless a test expects something else first.
func (r *rrRig) deliveries(rec *deliverymodel.Delivery) *mcpmocks.Deliveries {
	rec.TaskID, rec.TaskKey = r.work.ID, r.work.Key
	d := mcpmocks.NewDeliveries(r.t)
	r.cfg.Deliveries = d
	d.EXPECT().Get(mock.Anything, r.work.ID).Return(rec, nil).Maybe()
	return d
}

func rrOwn(d *mcpmocks.Deliveries) {
	d.EXPECT().CheckHead(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	d.EXPECT().Whose(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(delivery.Belongs{Own: true}, nil).Maybe()
}

func rrPR(number int, head, base string) deliverymodel.PR {
	return deliverymodel.PR{Repo: "acme/app", Number: number, State: deliverymodel.PROpen, Branch: "hero/WORK-1", HeadSHA: head, Base: base}
}

// Another commit can begin with the same digits, so a review starts only with the full id.
func TestStartReview_TheToolTakesOnlyAFullCommitID(t *testing.T) {
	read := "a1b2c3d4" + strings.Repeat("1", 32)
	for name, tc := range map[string]struct {
		sha     string
		refused bool
	}{
		"short":                      {read[:8], true},
		"only the last is left":      {read[:39], true},
		"short, in capitals":         {strings.ToUpper(read[:8]), true},
		"one digit too many":         {read + "1", true},
		"the name of a tag":          {"v1.2.3-beta", true},
		"in full":                    {read, false},
		"in full, capitals, spaces ": {" " + strings.ToUpper(read) + " ", false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			var in *task.ReviewStartInput
			if !tc.refused {
				r.starts(&in)
			}
			r.serve()
			if tc.refused {
				assert.Contains(t, r.refused("start_review", rrStart(tc.sha, "Opus", nil)), "sha must be the full commit id")
				return
			}
			r.must("start_review", rrStart(tc.sha, "Opus", nil))
			assert.Equal(t, read, in.SHA)
		})
	}
}

// The review of a task with an open pull request is about its last commit: an earlier one
// is refused, a commit of main is not tied to the request, and one into another branch is not named.
func TestStartReview_TiesTheReviewToThePullRequest(t *testing.T) {
	pushed := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	rec := &deliverymodel.Delivery{
		Commits:  []deliverymodel.Commit{{Repo: "acme/app", SHA: rrSHA}, {Repo: "acme/app", SHA: rrOther}},
		Branches: []deliverymodel.Branch{{Repo: "acme/app", Name: "hero/WORK-1", LastSHA: rrOther, At: pushed}},
	}
	rec.PRs = []deliverymodel.PR{rrPR(7, rrOther, "")}

	r := newRoundRig(t)
	rrOwn(r.deliveries(rec))
	var in *task.ReviewStartInput
	r.starts(&in)
	r.serve()
	assert.Contains(t, r.refused("start_review", rrStart(rrSHA, "Opus", nil)), "is not the last commit of pull request #7 in acme/app any more: review "+rrOther)

	assert.Contains(t, r.must("start_review", rrStart(strings.ToUpper(rrOther), "Opus", nil)), `"pull_request":{"repo":"acme/app","number":7}`)
	assert.Equal(t, rrOther, in.SHA)
	assert.Equal(t, &taskmodel.ReviewPR{Repo: "acme/app", Number: 7}, in.PR)

	main := strings.Repeat("c", 40)
	for name, tc := range map[string]struct {
		prs []deliverymodel.PR
		sha string
	}{
		"a commit of main":          {rec.PRs, main},
		"only into another branch":  {[]deliverymodel.PR{rrPR(3, rrOther, "next")}, rrOther},
		"a closed pull request too": {[]deliverymodel.PR{{Repo: "acme/app", Number: 8, State: deliverymodel.PRClosed, HeadSHA: main}}, main},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			rrOwn(r.deliveries(&deliverymodel.Delivery{PRs: tc.prs}))
			var got *task.ReviewStartInput
			r.starts(&got)
			assert.NotContains(t, r.serve().must("start_review", rrStart(tc.sha, "Opus", nil)), "pull_request")
			assert.Nil(t, got.PR)
			assert.Equal(t, tc.sha, got.SHA)
		})
	}
}

// The record follows events that may be late or lost, so GitHub is asked right before a
// review starts, about the open pull request and about a closed one of the commit.
func TestStartReview_NothingStartsWhileGitHubSaysSomethingElse(t *testing.T) {
	changed := errx.Conflict("pull request #7 in acme/app has just changed")
	closed := rrPR(7, rrSHA, "")
	closed.State = deliverymodel.PRClosed
	for name, rec := range map[string]*deliverymodel.Delivery{
		"open":   {PRs: []deliverymodel.PR{rrPR(7, rrSHA, "")}},
		"closed": {PRs: []deliverymodel.PR{closed}, Commits: []deliverymodel.Commit{{Repo: "acme/app", SHA: rrSHA}}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			d := r.deliveries(rec)
			d.EXPECT().CheckHead(mock.Anything, r.work.ID, mock.MatchedBy(func(p *deliverymodel.PR) bool { return p.Number == 7 })).Return(changed).Once()
			assert.Contains(t, r.serve().refused("start_review", rrStart(rrSHA, "Opus", nil)), "has just changed")
		})
	}
}

// A review starts only at a commit that is work of the task. One of main that names it may
// be read for the release alone, until it has its verdict.
func TestStartReview_ACommitThatIsNotWorkOfTheTask(t *testing.T) {
	about := []*taskmodel.Comment{{Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, About: rrSHA}}}
	for name, tc := range map[string]struct {
		of      delivery.Belongs
		said    []*taskmodel.Comment
		refused string
	}{
		"on the branch of another task":  {delivery.Belongs{Of: "DEMO-2"}, nil, "on the branch of DEMO-2"},
		"nobody knows it":                {delivery.Belongs{}, nil, "is not known as work of WORK-1"},
		"of main":                        {delivery.Belongs{OnMain: true}, nil, ""},
		"of main, it has its verdict":    {delivery.Belongs{OnMain: true}, about, "of the main branch has its verdict"},
		"of the task, whatever was said": {delivery.Belongs{Own: true}, about, ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			r.said = tc.said
			d := r.deliveries(&deliverymodel.Delivery{})
			d.EXPECT().Whose(mock.Anything, r.work.ID, mock.Anything, rrSHA).Return(tc.of, nil)
			var in *task.ReviewStartInput
			if tc.refused == "" {
				r.starts(&in)
			}
			r.serve()
			if tc.refused != "" {
				assert.Contains(t, r.refused("start_review", rrStart(rrSHA, "Opus", nil)), tc.refused)
				return
			}
			r.must("start_review", rrStart(rrSHA, "Opus", nil))
			require.NotNil(t, in)
			assert.Equal(t, !tc.of.Own, in.CommitOnly)
		})
	}
}
