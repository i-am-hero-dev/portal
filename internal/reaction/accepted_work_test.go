package reaction

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// No record is about the work: it was handed over before the setting was on, or somebody
// started the review with start_review. The verdicts on the task decide.
func TestHoldsClose_AnOkWithoutARecord(t *testing.T) {
	minute := 0
	next := func(c *taskmodel.Comment) *taskmodel.Comment {
		minute++
		c.CreatedAt = noon.Add(time.Duration(minute) * time.Minute)
		return c
	}
	verdict := func(v, sha string) *taskmodel.Comment {
		return next(&taskmodel.Comment{AuthorID: "t#s1", Review: &taskmodel.Review{Verdict: v, SHA: sha}})
	}
	ok := func(sha string) *taskmodel.Comment { return verdict(taskmodel.ReviewOK, sha) }
	back := func(sha string) *taskmodel.Comment { return verdict(taskmodel.ReviewBack, sha) }
	with := func(c *taskmodel.Comment, f func(c *taskmodel.Comment)) *taskmodel.Comment { f(c); return c }
	codex := func(sha string) *taskmodel.Comment {
		return with(ok(sha), func(c *taskmodel.Comment) { c.AuthorID = "t#codex-1" })
	}
	named := func(shas ...string) *taskmodel.Comment {
		refs := make([]taskmodel.CommitRef, 0, len(shas))
		for _, s := range shas {
			refs = append(refs, taskmodel.CommitRef{SHA: s})
		}
		return next(handOver(refs...))
	}
	inState := func(state, sha string) *taskmodel.Comment {
		return with(named(sha), func(c *taskmodel.Comment) { c.Report.State = state })
	}
	// The pull request has shaA and then shaB, as GitHub lists them after the merge or as
	// the pushes told before it.
	merged := &deliverymodel.Delivery{PRs: []deliverymodel.PR{{Repo: "acme/shop", Number: 1, State: deliverymodel.PRMerged, HeadSHA: shaB, MergeSHA: shaC, Commits: []string{shaA, shaB}}}}
	open := &deliverymodel.Delivery{PRs: []deliverymodel.PR{openPR(1, shaB)}, Commits: []deliverymodel.Commit{{Repo: "acme/shop", SHA: shaA, Start: true}, {Repo: "acme/shop", SHA: shaB, Prev: shaA}}}
	other := &deliverymodel.Delivery{PRs: []deliverymodel.PR{{Repo: "acme/other", Number: 2, State: deliverymodel.PRMerged, HeadSHA: shaB, Commits: []string{shaB}}}}
	unread := &deliverymodel.Delivery{PRs: []deliverymodel.PR{openPR(1, shaB)}}
	onMain := func(shas ...string) *deliverymodel.Delivery {
		d := &deliverymodel.Delivery{}
		for _, s := range shas {
			d.Commits = append(d.Commits, deliverymodel.Commit{Repo: "acme/shop", SHA: s, OnDefault: true})
		}
		return d
	}
	shaD := strings.Repeat("d4", 20)
	twoRepos := &deliverymodel.Delivery{PRs: []deliverymodel.PR{
		{Repo: "acme/shop", Number: 1, State: deliverymodel.PRMerged, HeadSHA: shaC, Commits: []string{shaA, shaC}},
		{Repo: "acme/web", Number: 2, State: deliverymodel.PRMerged, HeadSHA: shaB, Commits: []string{shaB}},
	}}
	pushedOver := &deliverymodel.Delivery{
		PRs:     []deliverymodel.PR{{Repo: "acme/shop", Number: 1, State: deliverymodel.PRMerged, HeadSHA: shaB, OldHeads: []string{shaA}, MergeSHA: shaC, Commits: []string{shaB}}},
		Commits: []deliverymodel.Commit{{Repo: "acme/shop", SHA: shaA, Start: true}, {Repo: "acme/shop", SHA: shaB, Start: true}, {Repo: "acme/shop", SHA: shaC, OnDefault: true}},
	}
	replacedPR := &deliverymodel.Delivery{
		PRs: []deliverymodel.PR{
			{Repo: "acme/shop", Number: 1, State: deliverymodel.PRClosed, HeadSHA: shaA},
			{Repo: "acme/shop", Number: 2, State: deliverymodel.PRMerged, HeadSHA: shaB, Commits: []string{shaB}},
		},
		Commits: []deliverymodel.Commit{{Repo: "acme/shop", SHA: shaA, Start: true}, {Repo: "acme/shop", SHA: shaB, Start: true}},
	}
	besides := &deliverymodel.Delivery{PRs: merged.PRs, Commits: []deliverymodel.Commit{{Repo: "acme/shop", SHA: shaD, OnDefault: true}}}
	told := func(shas ...string) (out []deliverymodel.Commit) { // by the pushes, each on the one before
		for i, s := range shas {
			c := deliverymodel.Commit{Repo: "acme/shop", SHA: s, Start: i == 0}
			if i > 0 {
				c.Prev = shas[i-1]
			}
			out = append(out, c)
		}
		return out
	}
	pr := func(state string, shas ...string) deliverymodel.PR {
		return deliverymodel.PR{Repo: "acme/shop", State: state, HeadSHA: shas[len(shas)-1], Commits: shas}
	}
	mergedAndTold := &deliverymodel.Delivery{PRs: merged.PRs, Commits: told(shaA, shaB)}
	closedBeside := &deliverymodel.Delivery{PRs: []deliverymodel.PR{pr(deliverymodel.PRClosed, shaA, shaC), pr(deliverymodel.PRMerged, shaA, shaB)}, Commits: told(shaA, shaB)}
	mergedTwice := &deliverymodel.Delivery{PRs: []deliverymodel.PR{pr(deliverymodel.PRMerged, shaA, shaB), pr(deliverymodel.PRMerged, shaA, shaD)}}
	mergedUnread := &deliverymodel.Delivery{PRs: []deliverymodel.PR{{Repo: "acme/shop", State: deliverymodel.PRMerged, HeadSHA: shaB}}}
	unreadBeside := &deliverymodel.Delivery{PRs: mergedUnread.PRs, Commits: told(shaA)}
	unreadElsewhere := &deliverymodel.Delivery{PRs: []deliverymodel.PR{{Repo: "acme/web", State: deliverymodel.PRMerged, HeadSHA: shaB}}, Commits: told(shaA)}
	branchOnly := &deliverymodel.Delivery{Branches: []deliverymodel.Branch{{Repo: "acme/shop", Name: "hero/DEMO-1", LastSHA: shaB, Old: []string{shaA}}}}
	headless := &deliverymodel.Delivery{PRs: []deliverymodel.PR{{Repo: "acme/shop", State: deliverymodel.PRMerged, MergeSHA: shaC, Commits: []string{shaA, shaB}}}, Commits: told(shaA)}
	stale := rec(shaA, StateBack)
	stale.Stale = true
	for name, tc := range map[string]struct {
		review  string // "" = a check
		said    spoken
		record  *deliverymodel.Delivery
		records []Record
		closes  bool
	}{
		"nothing was said":                                              {said: spoken{named(shaA)}},
		"an ok on it":                                                   {said: spoken{named(shaA), ok(shaA)}, closes: true},
		"an ok that names its first digits":                             {said: spoken{named(shaA), ok(shaA[:8])}, closes: true},
		"an ok, then the same report again":                             {said: spoken{named(shaA), ok(shaA), named(shaA)}, closes: true},
		"an ok on the head of its merged PR":                            {said: spoken{named(shaA, shaB), ok(shaB)}, record: merged, closes: true},
		"an ok on the head of its open PR":                              {said: spoken{named(shaA, shaB), ok(shaB)}, record: open, closes: true},
		"the merge commit is named too":                                 {said: spoken{named(shaA, shaB), ok(shaB), named(shaC)}, record: merged, closes: true},
		"an ok below the head only":                                     {said: spoken{named(shaA, shaB), ok(shaA)}, record: merged},
		"the merged head was never handed over":                         {said: spoken{named(shaA), ok(shaA)}, record: merged},
		"the same, and the pushes told of both commits":                 {said: spoken{named(shaA), ok(shaA)}, record: mergedAndTold},
		"an ok on the end of a closed PR that has it":                   {said: spoken{named(shaA), ok(shaC)}, record: closedBeside},
		"the same, and the merged one has its ok":                       {said: spoken{named(shaA), ok(shaC), ok(shaB)}, record: closedBeside, closes: true},
		"an ok on one of two merged PRs that have it":                   {said: spoken{named(shaA), ok(shaD)}, record: mergedTwice},
		"an ok on both":                                                 {said: spoken{named(shaA), ok(shaD), ok(shaB)}, record: mergedTwice, closes: true},
		"a merged PR may have it, its end has no ok":                    {said: spoken{named(shaA), ok(shaA)}, record: mergedUnread},
		"the same, and its end has one":                                 {said: spoken{named(shaA), ok(shaA), ok(shaB)}, record: mergedUnread, closes: true},
		"a merged PR may have it, only its end has an ok":               {said: spoken{named(shaA), ok(shaB)}, record: unreadBeside},
		"the same, and nothing says where it is":                        {said: spoken{named(shaA), ok(shaB)}, record: mergedUnread},
		"a back, then an ok on work that is still in progress":          {said: spoken{named(shaA), ok(shaA), back(shaB), inState(taskmodel.ReportWorking, shaD), ok(shaD)}, record: onMain(shaA, shaB, shaD)},
		"a back, then an ok on work that is blocked":                    {said: spoken{named(shaA), ok(shaA), back(shaB), inState(taskmodel.ReportBlocked, shaD), ok(shaD)}, record: onMain(shaA, shaB, shaD)},
		"a back, then an ok on work handed over since":                  {said: spoken{named(shaA), ok(shaA), back(shaB), named(shaA, shaD), ok(shaD)}, record: onMain(shaA, shaB, shaD), closes: true},
		"a back, then an ok on work named before it, handed over since": {said: spoken{named(shaA), ok(shaA), inState(taskmodel.ReportWorking, shaD), back(shaB), named(shaA, shaD), ok(shaD)}, record: onMain(shaA, shaB, shaD)},
		"a merged PR of another repo is not read":                       {said: spoken{named(shaA), ok(shaA)}, record: unreadElsewhere, closes: true},
		"nothing says where the work of a back is":                      {said: spoken{back(shaB), named(shaA), ok(shaA)}, record: &deliverymodel.Delivery{Commits: told(shaA)}},
		"a back on what a forced push replaced":                         {said: spoken{named(shaA), back(shaA), named(shaB), ok(shaB)}, record: pushedOver, closes: true},
		"Codex is asked for, another answers a back":                    {review: tasktier.ReviewCodex, said: spoken{named(shaA), back(shaB), ok(shaB), codex(shaA)}, record: onMain(shaA)},
		"the same, and Codex answers it too":                            {review: tasktier.ReviewCodex, said: spoken{named(shaA), back(shaB), codex(shaB), codex(shaA)}, record: onMain(shaA), closes: true},
		"what a forced push put in its place is merged":                 {said: spoken{named(shaA), ok(shaA)}, record: pushedOver},
		"the same, and that has an ok":                                  {said: spoken{named(shaA), ok(shaB)}, record: pushedOver, closes: true},
		"a back on a replaced commit, head named before":                {said: spoken{named(shaB), back(shaA), ok(shaB)}, record: pushedOver, closes: true},
		"a back, then an ok on a branch without a PR":                   {said: spoken{named(shaA), back(shaA), named(shaB), ok(shaB)}, record: branchOnly, closes: true},
		"a back, then an ok on work nobody handed over":                 {said: spoken{named(shaA), ok(shaA), back(shaB), ok(shaD)}, record: onMain(shaA, shaB, shaD)},
		"a back, then an ok on work of the same report":                 {said: spoken{named(shaB, shaA), back(shaB), ok(shaA), named(shaA)}, record: onMain(shaA, shaB)},
		"a merged PR whose head is not known":                           {said: spoken{named(shaA), ok(shaA)}, record: headless},
		"an ok on the merge commit":                                     {said: spoken{named(shaA), ok(shaC)}, record: merged, closes: true},
		"a back, then an ok on the head that was named before it":       {said: spoken{named(shaB), back(shaA), ok(shaB)}, record: merged, closes: true},
		"a back in another repo, then an ok on newer work":              {said: spoken{named(shaA, shaB), ok(shaA), back(shaB), named(shaC), ok(shaC)}, record: twoRepos},
		"the same, and the other repo has its ok":                       {said: spoken{named(shaA, shaB), ok(shaA), back(shaB), named(shaC), ok(shaC), ok(shaB)}, record: twoRepos, closes: true},
		"no report names work, a commit was pushed over":                {said: spoken{ok(shaB)}, record: pushedOver, closes: true},
		"no report names work, a PR was replaced":                       {said: spoken{ok(shaB)}, record: replacedPR, closes: true},
		"no report names work, nor the commit beside the PR":            {said: spoken{ok(shaB)}, record: besides, closes: true},
		"an ok below the open head":                                     {said: spoken{named(shaA), ok(shaA)}, record: open},
		"whether the PR has it is not known":                            {said: spoken{named(shaA), ok(shaB)}, record: unread},
		"an ok on another pull request":                                 {said: spoken{named(shaA, shaB), ok(shaB)}, record: other},
		"an ok, then a back on it":                                      {said: spoken{named(shaA), ok(shaA), back(shaA)}},
		"an ok, then a back on the head":                                {said: spoken{named(shaA), ok(shaA), back(shaB)}, record: merged},
		"an ok, then a back that names nothing":                         {said: spoken{named(shaA), ok(shaA), back("")}},
		"an ok that its reviewer took back":                             {said: spoken{named(shaA), ok(shaA), with(back(""), func(c *taskmodel.Comment) { c.Review.TakesBack = shaA })}},
		"an ok, then a late back":                                       {said: spoken{named(shaA), ok(shaA), with(back(""), func(c *taskmodel.Comment) { c.Review.Late = true })}, closes: true},
		"a back, then an ok on the fix above it":                        {said: spoken{named(shaA), back(shaA), named(shaA, shaB), ok(shaB)}, record: merged, closes: true},
		"a back, then an ok on it":                                      {said: spoken{named(shaA), back(shaA), ok(shaA)}, closes: true},
		"newer work was handed over":                                    {said: spoken{named(shaA), ok(shaA), named(shaA, shaB)}},
		"newer work was sent back, nobody handed it over":               {said: spoken{named(shaA), back(shaB), ok(shaA)}},
		"the same, and its fix has an ok":                               {said: spoken{named(shaA), back(shaB), ok(shaA), named(shaA, shaC), ok(shaC)}, record: onMain(shaA, shaB, shaC), closes: true},
		"nobody knows who said ok":                                      {said: spoken{named(shaA), with(ok(shaA), func(c *taskmodel.Comment) { c.Review.ReviewerUnknown = true })}},
		"the ok is no second opinion":                                   {said: spoken{named(shaA), with(ok(shaA), func(c *taskmodel.Comment) { c.Review.NoSecondOpinion = true })}},
		"Codex is asked for, another said ok":                           {review: tasktier.ReviewCodex, said: spoken{named(shaA), ok(shaA)}},
		"Codex is asked for and said ok, then another":                  {review: tasktier.ReviewCodex, said: spoken{named(shaA), codex(shaA), ok(shaA)}, closes: true},
		"security is asked for, Codex said ok":                          {review: tasktier.ReviewSecurity, said: spoken{named(shaA), codex(shaA)}},
		"only an old record has it, and an ok came since":               {said: spoken{named(shaA), back(shaA), ok(shaA)}, records: []Record{stale}, closes: true},
		"a review of it still goes on":                                  {said: spoken{named(shaA), ok(shaA)}, records: []Record{rec(shaA, StateRequested)}},
		"no report names work, each commit has an ok":                   {said: spoken{ok(shaA), ok(shaB)}, record: onMain(shaA, shaB), closes: true},
		"no report names what is on main":                               {record: onMain(shaA, shaB), closes: true},
		"no report names work, the merged head has an ok":               {said: spoken{ok(shaB)}, record: merged, closes: true},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{every: true, repos: []string{"acme/shop"}, record: tc.record}
			if tc.review != "" {
				w.every, w.gates, w.reactions = false, true, []tasktier.Reaction{{Review: tc.review, Holds: tasktier.HoldsBoth}}
			}
			for _, c := range tc.said {
				if c.Report != nil {
					w.report = c
				}
			}
			g, _ := gateOf(w, tc.records...)
			g.Said = tc.said
			why, err := g.HoldsClose(t.Context(), demoTask())
			require.NoError(t, err)
			assert.Equal(t, tc.closes, why == "", why)
		})
	}
}

// Who is refused although the commit has an ok is told which back is in the way.
func TestHoldsClose_NamesTheBackInTheWay(t *testing.T) {
	said := spoken{
		handOver(taskmodel.CommitRef{SHA: shaA}),
		{Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: shaB}},
		{Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: shaA}},
	}
	g, _ := gateOf(&world{every: true, repos: []string{"acme/shop"}, report: said[0]})
	g.Said = said
	why, err := g.HoldsClose(t.Context(), demoTask())
	require.NoError(t, err)
	assert.Contains(t, why, "commit "+shaA[:8]+", with a back on "+shaB[:8]+" that no ok answers, has none yet")
}
