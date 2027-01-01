package service

import (
	"testing"

	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/delivery/model"
)

// Its own "labeled" event must ask for nothing, or every label would start another look.
func TestService_PullRequest_LooksAtLabelsOnOpenAndPushOnly(t *testing.T) {
	w := newBranchWorld(t)
	labels := mocks.NewLabelLooks(t)
	labels.EXPECT().Look(mock.Anything, "u1", w.tasks["u1/DEMO-1"].ID).Return(nil).Times(3)
	w.svc.SetLabelLooks(labels)
	for _, action := range []string{"opened", "synchronize", "reopened", "labeled", "unlabeled", "edited", "closed"} {
		w.pull(delivery.PullRequest{Number: 3, Action: action, HeadBranch: "hero/DEMO-1", HeadSHA: sha("a"), BaseBranch: "main"})
	}
}

// A label event asks only for a revision that was not read; other events always read.
func TestService_PullRequest_ALabelEventReadsOnlyWhatIsNew(t *testing.T) {
	w := newBranchWorld(t)
	reads := mocks.NewPRTasks(t)
	named := mock.MatchedBy(func(pr *model.PR) bool { return pr.BaseSHA == sha("0") })
	reads.EXPECT().Read(mock.Anything, mock.Anything, "DEMO", named).Return(nil).Twice()
	reads.EXPECT().ReadIfNew(mock.Anything, mock.Anything, "DEMO", named).Return(nil).Times(3)
	w.svc.SetPRTasks(reads)
	for _, step := range []struct{ action, head string }{
		{"opened", "a"}, {"labeled", "a"}, {"unlabeled", "a"}, {"labeled", "b"}, {"synchronize", "c"},
	} {
		w.pull(delivery.PullRequest{Number: 3, Action: step.action, HeadBranch: "hero/DEMO-1", HeadSHA: sha(step.head), BaseBranch: "main", BaseSHA: sha("0")})
	}
}
