package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// pulls gives WORK-1 the pull requests 12 and 13, which are open, and the closed 1.
func (r *rig) pulls() {
	r.t.Helper()
	d := mocks.NewDeliveries(r.t)
	d.EXPECT().Get(mock.Anything, r.work.ID).Return(&deliverymodel.Delivery{TaskID: r.work.ID, TaskKey: r.work.Key, PRs: []deliverymodel.PR{
		{Repo: "acme/app", Number: 12, State: deliverymodel.PROpen, HeadSHA: builtHead},
		{Repo: "acme/app", Number: 1, State: deliverymodel.PRClosed, HeadSHA: "b"},
		{Repo: "acme/app", Number: 13, State: deliverymodel.PROpen, HeadSHA: "c"},
	}}, nil)
	r.cfg.Deliveries = d
}

func asksMerge(pull, hands string) map[string]any {
	q := map[string]any{"text": "May it be merged?", "why": "agents may not", "tried": "the rules file", "recommended": "Yes", "owner_hands": hands, "kind": "access"}
	if pull != "" {
		q["merge_pr"] = pull
	}
	return askArgs(q)
}

// The merge ends the question, so it cannot also ask for what the merge does not give.
func TestAskOwner_MergeWithAnotherApprovalRefused(t *testing.T) {
	r := newRig(t)
	r.pulls()
	r.serve()
	for field, value := range map[string]any{
		"publish": map[string]any{"repo": "acme/lib", "version": "v1.2.3", "sha": "0123456789abcdef0123456789abcdef01234567"},
		"commits": []string{"0123456"},
	} {
		q := map[string]any{"text": "May it be merged?", "why": "agents may not", "tried": "the rules file", "recommended": "Yes", "owner_hands": "permission to publish", "kind": "access", "merge_pr": "acme/app#12"}
		q[field] = value
		assert.Contains(t, r.refused("ask_owner", askArgs(q)), "cannot go with publish or commits", field)
	}
}

// A question that asks for a merge names an open pull request of the task. The mock of the
// service takes no question here, so nothing of a refused call is stored.
func TestAskOwner_MergePRRefused(t *testing.T) {
	r := newRig(t)
	r.pulls()
	r.serve()
	for _, c := range []struct{ pull, hands, want string }{
		{"", "Merge of acme/app PR #12", "acme/app#12"},
		{"acme/app#1", "the merge", "nothing to merge"},
		{"acme/app#2", "the merge", "no pull request of this task"},
		{"acme/web#12", "the merge", "no pull request of this task"},
		{"#12", "the merge", "owner/repo#12"},
		{"acme/app#012", "the merge", "owner/repo#12"},
	} {
		assert.Contains(t, r.refused("ask_owner", asksMerge(c.pull, c.hands)), c.want, c.pull)
	}
	for _, field := range []string{"text", "why", "recommended", "owner_hands"} {
		for _, name := range []string{"Merge PR #12?", "merge pull request 12", "https://github.com/acme/app/pull/12"} {
			q := map[string]any{"text": "May I?", "why": "agents may not", "tried": "the rules file", "recommended": "Yes", "owner_hands": "repository access", "kind": "access"}
			q[field] = name
			assert.Contains(t, r.refused("ask_owner", askArgs(q)), "merge_pr", "%s %q", field, name)
		}
	}
}

func TestAskOwner_MergePRIsStored(t *testing.T) {
	r := newRig(t)
	r.pulls()
	ok := &model.Comment{Review: &model.Review{Verdict: model.ReviewOK, SHA: builtHead}}
	r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return([]*model.Comment{ok}, nil).Twice()
	r.serve()
	pull := &model.PullRef{Repo: "acme/app", Number: 12, Head: builtHead}
	for _, c := range []struct {
		pull, hands string
		want        *model.PullRef
	}{{"none", "a token for the check of #12", nil}, {"", "a token for #123", nil}, {"ACME/app#12", "the merge", pull}} {
		var got []task.QuestionInput
		r.asks(&got)
		r.must("ask_owner", asksMerge(c.pull, c.hands))
		require.Len(t, got, 1)
		assert.Equal(t, c.want, got[0].MergePR, c.pull)
	}
	r.work.Questions = []model.Question{{ID: "Q1", Text: "May it be merged?", MergePR: pull}}
	r.noComments()
	assert.Contains(t, r.must("get_task", map[string]any{"task_key": "WORK-1"}), `"merge_pr":"acme/app#12"`)
}
