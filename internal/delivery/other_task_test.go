package delivery_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
)

// records has the record of the task, nil for none, and those that hold the commit.
type records struct {
	own    *model.Delivery
	others []model.Delivery
}

func (r records) Find(context.Context, bson.ObjectID) (*model.Delivery, error) {
	if r.own == nil {
		return nil, delivery.ErrNotFound
	}
	return r.own, nil
}
func (r records) Holding(context.Context, string) ([]model.Delivery, error) { return r.others, nil }

func TestWhose(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	id := bson.NewObjectID()
	own := func(prs ...model.PR) *model.Delivery { return &model.Delivery{TaskID: id, TaskKey: "DEMO-1", PRs: prs} }
	other := func(d model.Delivery) []model.Delivery { //nolint:gocritic // a test
		d.TaskID, d.TaskKey = bson.NewObjectID(), "DEMO-2"
		return []model.Delivery{d}
	}
	pr := func(branch, head string) model.PR {
		return model.PR{Repo: "acme/shop", State: model.PROpen, Branch: branch, HeadSHA: head}
	}
	with := func(p model.PR, set func(*model.PR)) *model.Delivery { //nolint:gocritic // a test
		set(&p)
		return own(p)
	}
	old, below := pr("hero/DEMO-2", a), pr("hero/DEMO-2", a)
	old.OldHeads, below.Commits = []string{b}, []string{b}
	pushes := []model.Commit{{Repo: "acme/shop", SHA: b, Start: true}, {Repo: "acme/shop", SHA: a, Prev: b}}
	branch, pushed := own(), own()
	branch.Branches = []model.Branch{{Repo: "acme/shop", Name: "hero/DEMO-1", LastSHA: b}}
	pushed.Branches, pushed.Commits = []model.Branch{{Repo: "acme/shop", Name: "hero/DEMO-1", LastSHA: a}}, pushes
	replaced := with(pr("hero/DEMO-1", strings.Repeat("c", 40)), func(p *model.PR) { p.OldHeads = []string{a} })
	replaced.Commits = pushes
	onMain := own(pr("hero/DEMO-1", a))
	onMain.Commits = []model.Commit{{SHA: b, OnDefault: true}}
	isOwn, isMain, unknown := delivery.Belongs{Own: true}, delivery.Belongs{OnMain: true}, delivery.Belongs{}
	of := func(key string) delivery.Belongs { return delivery.Belongs{Elsewhere: true, Of: key} }
	for name, tc := range map[string]struct {
		r        records
		reported []string
		want     delivery.Belongs
	}{
		"the head of its own branch":           {r: records{own: own(pr("hero/DEMO-1", b))}, want: isOwn},
		"a person's branch with the key":       {r: records{own: own(pr("feature/demo-1-prices", b))}, want: isOwn},
		"on both branches":                     {r: records{own: own(pr("hero/DEMO-2", b), pr("hero/DEMO-1", b))}, want: isOwn},
		"reported":                             {reported: []string{a, strings.ToUpper(b)}, want: isOwn},
		"reported, on the branch of another":   {r: records{own: own(pr("hero/DEMO-2", b))}, reported: []string{b}, want: isOwn},
		"reported by its first digits":         {reported: []string{b[:7], b[:39]}, want: unknown},
		"nobody knows it, nothing is reported": {want: unknown},
		"nobody knows it, the task has work":   {r: records{own: own(pr("hero/DEMO-1", a))}, reported: []string{a}, want: unknown},
		"an old head of its own":               {r: records{own: with(pr("hero/DEMO-1", a), func(p *model.PR) { p.OldHeads = []string{b} })}, want: unknown},
		"a commit of its own pull request":     {r: records{own: with(pr("hero/DEMO-1", a), func(p *model.PR) { p.Commits = []string{b} })}, want: unknown},
		"its merge":                            {r: records{own: with(pr("hero/DEMO-1", a), func(p *model.PR) { p.MergeSHA = b })}, want: unknown},
		"its branch without a pull request":    {r: records{own: branch}, want: unknown},
		"below the head of its branch":         {r: records{own: pushed}, want: unknown},
		"below an old head of its own":         {r: records{own: replaced}, want: unknown},
		"a branch that is not known":           {r: records{own: own(pr("", b))}, want: unknown},
		"a fork":                               {r: records{own: with(pr("hero/DEMO-1", b), func(p *model.PR) { p.Fork = true })}, want: of("")},
		"on main, its message names the task":  {r: records{own: onMain}, want: isMain},
		"on main in the record of another":     {r: records{own: own(pr("hero/DEMO-1", a)), others: other(model.Delivery{Commits: onMain.Commits})}, want: unknown},
		"only the title names the task":        {r: records{own: own(pr("hero/DEMO-2", b))}, want: of("DEMO-2")},
		"a longer key":                         {r: records{own: own(pr("hero/DEMO-12", b))}, want: of("DEMO-12")},
		"an old head of another":               {r: records{own: own(old)}, want: of("DEMO-2")},
		"below the head of another":            {r: records{own: own(below)}, want: of("DEMO-2")},
		"a person's branch":                    {r: records{own: own(pr("fix-prices", b))}, want: of("")},
		"only the other knows its old head":    {r: records{others: other(model.Delivery{PRs: []model.PR{old}})}, want: of("DEMO-2")},
		"only the other knows its branch":      {r: records{others: other(model.Delivery{Branches: []model.Branch{{Name: "hero/DEMO-2", LastSHA: b}}})}, want: of("DEMO-2")},
	} {
		got, err := delivery.Whose(t.Context(), tc.r, id, tc.reported, b)
		require.NoError(t, err)
		assert.Equal(t, tc.want, got, name)
	}
}
