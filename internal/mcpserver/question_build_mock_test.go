package mcpserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/utc"
)

const builtHead = "0123456789abcdef0123456789abcdef01234567"

var (
	noGreen  = &deliverymodel.MergeGate{SHA: builtHead, Build: "build", BuildKnown: true}
	green    = &deliverymodel.CIResult{Check: "build", Passed: true}
	okOnHead = &taskmodel.Comment{Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: builtHead}}
	noBuild  = lookedAt(&deliverymodel.MergeGate{SHA: builtHead, BuildKnown: true})
	built    = lookedAt(&deliverymodel.MergeGate{SHA: builtHead, Build: "build", BuildKnown: true, Built: true})
)

func lookedAt(g *deliverymodel.MergeGate) *deliverymodel.MergeGate {
	g.At = utc.Now()
	return g
}

// buildRig serves WORK-1 with one open pull request and the reviews said.
func buildRig(t *testing.T, pr deliverymodel.PR, autoMerge bool, said ...*taskmodel.Comment) *rig {
	return buildRigOf(t, pr, nil, autoMerge, said...)
}

func buildRigOf(t *testing.T, pr deliverymodel.PR, judged []deliverymodel.AutoMerge, autoMerge bool, said ...*taskmodel.Comment) *rig {
	r := newRig(t)
	r.work.Status = taskmodel.StatusReview
	pr.Repo, pr.Number, pr.State, pr.HeadSHA = "acme/app", 12, deliverymodel.PROpen, builtHead
	pr.Branch = taskkey.Branch(r.work.Key)
	d := mocks.NewDeliveries(t)
	d.EXPECT().Get(mock.Anything, r.work.ID).Return(&deliverymodel.Delivery{TaskKey: r.work.Key, PRs: []deliverymodel.PR{pr}, AutoMerges: judged}, nil)
	r.cfg.Deliveries = d
	r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return(said, nil).Maybe()
	settings := mocks.NewProjectSettings(t)
	settings.EXPECT().ForProject(mock.Anything, mock.Anything).Return(&runnermodel.RunDefault{AutoMerge: autoMerge}, nil).Maybe()
	r.serve(func(s *mcpserver.Server) { s.WithProjectSettings(settings) })
	return r
}

// asksFor expects the question to be refused with want, or stored when want is "".
func asksFor(t *testing.T, r *rig, want, name string) {
	if want != "" {
		text := r.refused("ask_owner", asksMerge("acme/app#12", "the merge"))
		assert.Contains(t, text, want, name)
		assert.NotContains(t, text, "none", "%s: no way round the check is named", name)
		return
	}
	var got []task.QuestionInput
	r.asks(&got)
	r.must("ask_owner", asksMerge("acme/app#12", "the merge"))
	require.Len(t, got, 1, name)
}

// A merge is asked for only once the build of the head is green.
func TestAskOwner_MergePRWaitsForTheBuild(t *testing.T) {
	for name, c := range map[string]struct {
		pr        deliverymodel.PR
		autoMerge bool
		want      string // "" = the question is stored
	}{
		"not built":             {deliverymodel.PR{Gate: noGreen}, true, "check build is not green on its head 0123456"},
		"red":                   {deliverymodel.PR{CI: &deliverymodel.CIResult{Check: "build"}}, true, "check build failed on its head 0123456"},
		"pushed":                {deliverymodel.PR{Build: "build"}, true, "check build is not green"},
		"a check renamed since": {deliverymodel.PR{CI: green, Gate: lookedAt(&deliverymodel.MergeGate{SHA: builtHead, Build: "new", BuildKnown: true})}, true, "check new is not green on its head"},
		"green, not looked at":  {deliverymodel.PR{CI: green, Build: "build"}, true, "check build has passed and iamhero has not confirmed it yet"},
		"never looked at":       {deliverymodel.PR{}, true, "not known yet whether its head 0123456 has a build"},
		"no look will come":     {deliverymodel.PR{}, false, ""},
		"into another branch":   {deliverymodel.PR{Base: "release"}, true, ""},
		"green":                 {deliverymodel.PR{CI: green, Gate: built}, true, ""},
		"green by name alone":   {deliverymodel.PR{CI: green}, true, "not known yet"},
		"a look that is old": {deliverymodel.PR{Gate: &deliverymodel.MergeGate{SHA: builtHead, Build: "build", BuildKnown: true, Built: true, At: utc.Now().Add(-3 * time.Hour)}}, true,
			"not known yet"},
		"a review not accepted": {deliverymodel.PR{Gate: lookedAt(&deliverymodel.MergeGate{SHA: builtHead, BuildKnown: true, Checks: []deliverymodel.GateCheck{
			{Name: deliverymodel.GateReviews, State: deliverymodel.GateWaits, Reason: "the ok is the author's own"},
		}})}, true, "did not accept a review"},
		"known to have no build": {deliverymodel.PR{Gate: noBuild}, true, ""},
	} {
		t.Run(name, func(t *testing.T) { asksFor(t, buildRig(t, c.pr, c.autoMerge, okOnHead), c.want, name) })
	}
}

// Without a look nothing is known, whatever stopped it.
func TestAskOwner_MergePRNoLook(t *testing.T) {
	for name, auto := range map[string][]deliverymodel.AutoMerge{
		"never judged":               nil,
		"judged and stopped":         {{Repo: "acme/app", Number: 12, SHA: builtHead, Outcome: deliverymodel.AutoMergeNotMerged}},
		"a look that could not read": {{Repo: "acme/app", Number: 12, SHA: builtHead, Outcome: deliverymodel.AutoMergeNotMerged, Reason: "no answer; " + tasktier.UnavailableMark}},
	} {
		t.Run(name, func(t *testing.T) {
			want := "not known yet"

			asksFor(t, buildRigOf(t, deliverymodel.PR{}, auto, true, okOnHead), want, name)
		})
	}
}

// withdraws expects Q1 to be withdrawn, and stores that.
func (r *rig) withdraws() {
	r.tasks.MergeQuestions.EXPECT().WithdrawMergeQuestions(mock.Anything, r.work.ID, []string{"Q1"}, mock.Anything).RunAndReturn(
		func(context.Context, bson.ObjectID, []string, string) error {
			at := utc.Now()
			r.work.Questions = []taskmodel.Question{{ID: "Q1", Answer: "Withdrawn: it changed", AnsweredWith: taskmodel.AnswerMoot, AnsweredAt: &at}}
			return nil
		}).Once()
}

// The push or the back lands between the admission and the store.
func TestAskOwner_MergePRChangedWhileAsked(t *testing.T) {
	back := &taskmodel.Comment{CreatedAt: utc.Now(), Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: builtHead}}
	for name, c := range map[string]struct {
		head  string
		later []*taskmodel.Comment
	}{
		"a push":                          {"f" + builtHead[1:], []*taskmodel.Comment{okOnHead}},
		"a back":                          {builtHead, []*taskmodel.Comment{okOnHead, back}},
		"a replaced head with its own ok": {"f" + builtHead[1:], []*taskmodel.Comment{{Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: "f" + builtHead[1:]}}}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			rec := func(head string) *deliverymodel.Delivery {
				return &deliverymodel.Delivery{TaskKey: r.work.Key, PRs: []deliverymodel.PR{{Repo: "acme/app", Number: 12, State: deliverymodel.PROpen, HeadSHA: head, CI: green}}}
			}
			d := mocks.NewDeliveries(t)
			d.EXPECT().Get(mock.Anything, r.work.ID).Return(rec(builtHead), nil).Once()
			d.EXPECT().Get(mock.Anything, r.work.ID).Return(rec(c.head), nil).Once()
			r.cfg.Deliveries = d
			r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return([]*taskmodel.Comment{okOnHead}, nil).Once()
			r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return(c.later, nil).Maybe()
			r.serve()
			var got []task.QuestionInput
			r.asks(&got)
			r.withdraws()
			assert.Contains(t, r.must("ask_owner", asksMerge("acme/app#12", "the merge")), "withdrawn, the pull request changed", name)
		})
	}
}

// A green build is not a review: the ok has to stand on the head.
func TestAskOwner_MergePRWaitsForTheOK(t *testing.T) {
	back := func(sha string) *taskmodel.Comment {
		return &taskmodel.Comment{CreatedAt: utc.Now(), Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: sha}}
	}
	ownOK := &taskmodel.Comment{Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: builtHead, NoSecondOpinion: true}}
	for name, said := range map[string][]*taskmodel.Comment{
		"no review":                 nil,
		"a back":                    {okOnHead, back(builtHead)},
		"a back without a commit":   {okOnHead, back("")},
		"an ok of the author's own": {ownOK},
		"an ok of another head":     {{Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: "f" + builtHead[1:]}}},
	} {
		t.Run(name, func(t *testing.T) {
			asksFor(t, buildRig(t, deliverymodel.PR{CI: green}, true, said...), "no ok stands on its head 0123456", name)
		})
	}
}

// The pull request is closed, or gone, between the check and the second look.
func TestAskOwner_MergePRGoneWhileAsked(t *testing.T) {
	pr := deliverymodel.PR{Repo: "acme/app", Number: 12, State: deliverymodel.PROpen, HeadSHA: builtHead, CI: green}
	closed := pr
	closed.State = deliverymodel.PRClosed
	for name, then := range map[string][]deliverymodel.PR{"closed": {closed}, "gone": nil} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			d := mocks.NewDeliveries(t)
			d.EXPECT().Get(mock.Anything, r.work.ID).Return(&deliverymodel.Delivery{PRs: []deliverymodel.PR{pr}}, nil).Once()
			d.EXPECT().Get(mock.Anything, r.work.ID).Return(&deliverymodel.Delivery{PRs: then}, nil).Once()
			r.cfg.Deliveries = d
			r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return([]*taskmodel.Comment{okOnHead}, nil).Once()
			r.serve()
			var got []task.QuestionInput
			r.asks(&got)
			r.withdraws()
			r.must("ask_owner", asksMerge("acme/app#12", "the merge"))
		})
	}
}
