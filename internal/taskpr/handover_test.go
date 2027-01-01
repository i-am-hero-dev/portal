package taskpr

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/prpolicy"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

type fakeGitHub struct {
	rules    map[string]prpolicy.Policy
	rulesErr error
	pulls    map[int]Pull
	// broken are the pull requests that cannot be read.
	broken []int
	// fails is how many of the next reads fail, whatever is asked for.
	fails int
	// unlisted are commits of a pull request that GitHub does not list.
	unlisted []string
	// has are the commits of each repo.
	has    map[string][]string
	hasErr error
	made   time.Time
}

var errDown = errors.New("502")

func (g *fakeGitHub) down() error {
	if g.fails > 0 {
		g.fails--
		return errDown
	}
	return nil
}

func (g *fakeGitHub) Holds(_ context.Context, _, _ string, _ *Pull, sha string) (bool, error) {
	return slices.Contains(g.unlisted, sha), g.down()
}

func (g *fakeGitHub) Made(_ context.Context, _, repo, sha string) (time.Time, error) {
	if !slices.Contains(g.has[repo], sha) {
		return time.Time{}, cmp.Or(g.hasErr, g.down())
	}
	return g.made, nil
}

func (g *fakeGitHub) Open(context.Context, *ghinstall.Use, string, *Draft) (Opened, error) {
	return Opened{}, errors.New("not here")
}

func (g *fakeGitHub) Rules(_ context.Context, _, repo string) (prpolicy.Policy, error) {
	return g.rules[repo], cmp.Or(g.rulesErr, g.down())
}

func (g *fakeGitHub) Pull(_ context.Context, _, _ string, n int) (Pull, error) {
	if slices.Contains(g.broken, n) {
		return Pull{}, errDown
	}
	return g.pulls[n], g.down()
}

type oneRecord struct {
	delivery.Storage
	rec *model.Delivery
}

func (o oneRecord) Find(context.Context, bson.ObjectID) (*model.Delivery, error) {
	if o.rec == nil {
		return nil, delivery.ErrNotFound
	}
	return o.rec, nil
}

// asked are the repos that asked for pull requests when they were last read.
type asked map[string]bool

func (a asked) Asked(_ context.Context, repo string) (asks, known bool, err error) {
	asks, known = a[repo]
	return asks, known, nil
}

func (a asked) Keep(_ context.Context, repo string, asks bool) error {
	a[repo] = asks
	return nil
}

type runPRs []automerge.RunPR

func (r runPRs) PRs(context.Context, bson.ObjectID) ([]automerge.RunPR, error) { return r, nil }

func TestCheckHandOver(t *testing.T) {
	readPause = 0
	created := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	after, before := created.Add(time.Hour), created.Add(-time.Hour)
	const app, docs, branch = "acme/app", "acme/docs", "hero/DEMO-1"
	one, two := strings.Repeat("a", 40), strings.Repeat("b", 40)
	asks := map[string]prpolicy.Policy{app: {Required: true}}
	record := &model.Delivery{Opened: []model.OpenedPR{{Repo: app, Number: 7}, {Repo: app, Number: 9}}}
	own := func(change func(p *Pull)) map[int]Pull { // 7 was closed
		p := Pull{Open: true, HeadRef: branch, HeadRepo: "Acme/App", BaseRepo: "acme/app", Base: "main", DefaultBranch: "main", Commits: []string{one}, All: true}
		if change != nil {
			change(&p)
		}
		return map[int]Pull{7: {}, 9: p}
	}
	big := own(func(p *Pull) { p.All = false })
	both := []string{app, docs}
	commits := func(sha ...string) taskmodel.Report {
		var r taskmodel.Report
		for _, s := range sha {
			r.Commits = append(r.Commits, taskmodel.CommitRef{SHA: s})
		}
		return r
	}
	noCode, again := taskmodel.Report{NoCode: true}, "Nothing is saved: report again in a minute"
	for name, tc := range map[string]struct {
		github fakeGitHub
		rec    *model.Delivery
		runs   runPRs
		repos  []string
		report taskmodel.Report
		err    string
	}{
		"a project without pull requests": {report: commits(one)},
		"no pull request":                 {github: fakeGitHub{rules: asks}, report: commits(one), err: "push the branch hero/DEMO-1, call open_pr"},
		"no code":                         {github: fakeGitHub{rules: asks}, report: noCode},
		"no code, but commits":            {github: fakeGitHub{rules: asks}, report: taskmodel.Report{NoCode: true, Commits: commits(one).Commits}, err: "the report lists commits"},
		"no code, but an open one":        {github: fakeGitHub{rules: asks, pulls: own(nil)}, rec: record, report: noCode, err: "PR #9 of acme/app is open"},
		"the open one":                    {github: fakeGitHub{rules: asks, pulls: own(nil)}, rec: record, report: commits(one[:8])},
		"one that a run opened":           {github: fakeGitHub{rules: asks, pulls: own(nil)}, runs: runPRs{{Repo: "Acme/App", Number: 9}}, report: commits(one)},
		"a commit that was not pushed":    {github: fakeGitHub{rules: asks, pulls: own(nil)}, rec: record, report: commits(one, two), err: "commit " + two + " is not in PR #9"},
		"merged already":                  {github: fakeGitHub{rules: asks, pulls: own(func(p *Pull) { p.Open, p.Merged = false, true })}, rec: record, report: commits(one)},
		"only a closed one":               {github: fakeGitHub{rules: asks}, rec: record, report: commits(one), err: "call open_pr"},

		// what GitHub does not answer
		"rules that cannot be read":              {github: fakeGitHub{rulesErr: errDown}, report: commits(one), err: again},
		"rules that cannot be read, no code":     {github: fakeGitHub{rulesErr: errDown}, report: noCode, err: again},
		"rules that cannot be used":              {github: fakeGitHub{rulesErr: prpolicy.ErrUnusable}, report: commits(one), err: "have the file corrected"},
		"GitHub answers at the third time":       {github: fakeGitHub{rules: asks, pulls: own(nil), fails: 2}, rec: record, report: commits(one)},
		"the pull request cannot be read":        {github: fakeGitHub{rules: asks, broken: []int{9}}, rec: record, report: commits(one), err: "PR #9 of acme/app could not be read"},
		"nor can it with no code":                {github: fakeGitHub{rules: asks, broken: []int{7}}, rec: record, report: noCode, err: again},
		"an old one that the work does not need": {github: fakeGitHub{rules: asks, pulls: own(nil), broken: []int{7}}, rec: record, report: commits(one)},
		"an old one that may have the commit":    {github: fakeGitHub{rules: asks, pulls: own(nil), broken: []int{7}}, rec: record, report: commits(two), err: "PR #7 of acme/app could not be read"},

		// every commit is looked for
		"one that GitHub does not list":     {github: fakeGitHub{rules: asks, pulls: big, unlisted: []string{two}}, rec: record, report: commits(one, two)},
		"a stranger in a big pull request":  {github: fakeGitHub{rules: asks, pulls: big}, rec: record, report: commits(two), err: "commit " + two + " is not in PR #9"},
		"one of a repo that asks for none":  {github: fakeGitHub{rules: asks, pulls: own(nil), has: map[string][]string{docs: {two}}, made: before}, rec: record, repos: both, report: commits(one, two)},
		"a stranger beside such a repo":     {github: fakeGitHub{rules: asks, pulls: own(nil)}, rec: record, repos: both, report: commits(one, two), err: "commit " + two + " is not in PR #9"},
		"all work in such a repo":           {github: fakeGitHub{rules: asks, has: map[string][]string{docs: {two}}, made: after}, repos: both, report: commits(two)},
		"an old commit of such a repo":      {github: fakeGitHub{rules: asks, has: map[string][]string{docs: {two}}, made: before}, repos: both, report: commits(two), err: "call open_pr"},
		"such a repo cannot be read":        {github: fakeGitHub{rules: asks, pulls: own(nil), hasErr: errDown}, rec: record, repos: both, report: commits(two), err: again},
		"a pull request of such a repo":     {github: fakeGitHub{rules: asks, pulls: own(nil)}, rec: &model.Delivery{Opened: []model.OpenedPR{{Repo: docs, Number: 9}}}, repos: both, err: "call open_pr"},
		"an id that is too short to be one": {github: fakeGitHub{rules: asks, pulls: own(nil)}, rec: record, report: commits(one[:6]), err: "is not in PR #9"},

		// where it goes
		"into another branch":         {github: fakeGitHub{rules: asks, pulls: own(func(p *Pull) { p.Base = "release" })}, rec: record, report: commits(one), err: "into release, and the task is handed over with one"},
		"from another branch":         {github: fakeGitHub{rules: asks, pulls: own(func(p *Pull) { p.HeadRef = "x" })}, rec: record, report: commits(one), err: "goes from x"},
		"from a fork":                 {github: fakeGitHub{rules: asks, pulls: own(func(p *Pull) { p.HeadRepo = "bob/app" })}, rec: record, report: commits(one), err: "of bob/app"},
		"the repo was renamed":        {github: fakeGitHub{rules: asks, pulls: own(func(p *Pull) { p.HeadRepo, p.BaseRepo = "acme/new", "acme/new" })}, rec: record, report: commits(one), err: "Have the owner put acme/new in place of acme/app"},
		"only the target was renamed": {github: fakeGitHub{rules: asks, pulls: own(func(p *Pull) { p.BaseRepo = "acme/new" })}, rec: record, report: commits(one), err: "PR #9 of acme/app goes from"},
		"no code, but one elsewhere":  {github: fakeGitHub{rules: asks, pulls: own(func(p *Pull) { p.Base = "release" })}, rec: record, report: noCode, err: "PR #9 of acme/app is open"},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.repos == nil {
				tc.repos = []string{app}
			}
			s := &Service{GitHub: &tc.github, Records: oneRecord{rec: tc.rec}, Policies: asked{}, Runs: tc.runs, Log: zap.NewNop(),
				Repos: func(context.Context, bson.ObjectID) ([]string, error) { return slices.Clone(tc.repos), nil }}
			err := s.CheckHandOver(tenant.Set(t.Context(), "u1"), &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", CreatedAt: created}, &tc.report)
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestCheckMoveToReview(t *testing.T) {
	readPause = 0
	for name, tc := range map[string]struct {
		github fakeGitHub
		asked  asked
		page   bool
		none   bool // the project has no repo
		err    string
	}{
		"a project without pull requests": {},
		"that one while GitHub is down":   {github: fakeGitHub{rulesErr: errDown}, asked: asked{"acme/app": false}, err: "in a minute"},
		"on a page GitHub is not asked":   {github: fakeGitHub{rulesErr: errDown}, asked: asked{"acme/app": false}, page: true, err: "hand it over with report_progress"},
		"on a page of one without a repo": {page: true, none: true},
		"its file is broken now":          {github: fakeGitHub{rulesErr: prpolicy.ErrUnusable}, asked: asked{"acme/app": false}, err: "have the file corrected"},
		"one that asked before":           {github: fakeGitHub{rulesErr: errDown}, asked: asked{"acme/app": true}, err: "in a minute"},
		"one that requires them":          {github: fakeGitHub{rules: map[string]prpolicy.Policy{"acme/app": {Required: true}}}, err: "hand it over with report_progress"},
		"rules that cannot be read":       {github: fakeGitHub{rulesErr: errDown}, err: "in a minute"},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.asked == nil {
				tc.asked = asked{}
			}
			s := &Service{GitHub: &tc.github, Records: oneRecord{}, Policies: tc.asked, Runs: runPRs{}, Log: zap.NewNop(),
				Repos: func(context.Context, bson.ObjectID) ([]string, error) {
					if tc.none {
						return nil, nil
					}
					return []string{"acme/app"}, nil
				}}
			err := s.CheckMoveToReview(tenant.Set(t.Context(), "u1"), &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}, tc.page)
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
		})
	}
}
