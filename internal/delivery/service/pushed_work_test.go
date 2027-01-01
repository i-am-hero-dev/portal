package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
)

type pushedWork struct {
	told map[bson.ObjectID][]delivery.PushedWorkOf
	fail error
}

func (p *pushedWork) Pushed(_ context.Context, id bson.ObjectID, w delivery.PushedWorkOf) error {
	p.told[id] = append(p.told[id], w)
	return p.fail
}

func TestService_Push_TellsOfWorkOnTheDefaultBranch(t *testing.T) {
	w := newBranchWorld(t)
	p := &pushedWork{told: map[bson.ObjectID][]delivery.PushedWorkOf{}, fail: errors.New("no temporal")} // the webhook does not fail
	w.svc.SetPushedWork(p)
	one, two := w.tasks["u1/DEMO-1"].ID, w.tasks["u1/DEMO-2"].ID

	w.push("main",
		delivery.PushCommit{SHA: sha("a"), Message: "fix: rounding (DEMO-1)\n\nWhy: seen in DEMO-2"},
		delivery.PushCommit{SHA: sha("b"), Message: "[WIP] fix: more (DEMO-1)"},
		delivery.PushCommit{SHA: sha("c"), Message: "docs: no task"},
		delivery.PushCommit{SHA: sha("d"), Message: "fix: the tests (DEMO-1)"},
		delivery.PushCommit{SHA: sha("e"), Message: "fix: typo (DEMO-99)"},
	)
	main := delivery.PushedWorkOf{Repo: "acme/app", SHAs: []string{sha("a"), sha("d")}}
	assert.Equal(t, map[bson.ObjectID][]delivery.PushedWorkOf{one: {main}}, p.told, "a mention in the text is not the work of that task")

	w.push("feature", delivery.PushCommit{SHA: sha("f"), Message: "fix: elsewhere (DEMO-2)"})
	assert.NotContains(t, p.told, two, "another branch")

	w.own(7, "opened", "", "f")
	assert.Equal(t, []delivery.PushedWorkOf{main, {Repo: "acme/app", PR: 7}}, p.told[one], "the pull request is looked at")
}
