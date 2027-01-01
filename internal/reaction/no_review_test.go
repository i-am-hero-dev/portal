package reaction

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/utc"
)

// The desk says what the task page shows.
func TestWorker_AHandOverWithoutAReviewSaysWhy(t *testing.T) {
	const off = "is off for the project"
	pr := &deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: []deliverymodel.PR{openPR(7, shaA)}}
	for name, tc := range map[string]struct {
		w    *world
		said []*taskmodel.Comment
		why  string
	}{
		"the first of a pull request": {w: &world{report: handOver(taskmodel.CommitRef{SHA: shaA}), record: pr}, why: off},
		"another review said ok after the back": {
			w: &world{report: handOver(taskmodel.CommitRef{SHA: shaA}), record: pr}, why: off,
			said: []*taskmodel.Comment{{CreatedAt: noon, Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: shaB}}, {CreatedAt: noon.Add(1), Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: shaB}}},
		},
		"nothing to read": {w: &world{every: true, report: handOver()}, why: "names no commit"},
	} {
		t.Run(name, func(t *testing.T) {
			tc.w.report.CreatedAt = noon.Add(time.Hour)
			p := newPlanned(tc.w)
			p.l.named = false
			p.d.status = taskmodel.StatusReview
			p.Planner.Said = &pushedWorld{world: tc.w, said: tc.said}
			p.handOver(t)
			p.handOver(t)
			assert.Empty(t, tc.w.stored)
			require.Len(t, p.d.comments, 1, "once per hand-over")
			assert.Contains(t, p.d.comments[0], tc.why)

			p.d.steps++ // sent back and handed over again
			p.handOver(t)
			assert.Len(t, p.d.comments, 2)
		})
	}
	for name, set := range map[string]func(p *planned, said *pushedWorld){
		"a verdict came since": func(_ *planned, said *pushedWorld) { said.verdict(taskmodel.ReviewOK, shaA, noon.Add(time.Hour)) },
		"a review came since": func(p *planned, _ *pushedWorld) {
			p.w.stored = []*Record{{Repo: "acme/shop", SHA: shaA, State: StateBack, CreatedAt: noon.Add(time.Hour)}}
		},
		"it was read before the hand-over": func(_ *planned, said *pushedWorld) { said.verdict(taskmodel.ReviewOK, shaA, noon.Add(-time.Hour)) },
		"somebody reviews it": func(p *planned, _ *pushedWorld) {
			p.d.hold = &taskmodel.ReviewHold{SHA: shaA, ExpiresAt: utc.Now().Add(time.Hour)}
		},
		"the end above what the report names was read": func(p *planned, said *pushedWorld) {
			p.w.record = &deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: []deliverymodel.PR{openPR(7, shaB)}}
			p.Planner.Commits = branches{finder{p.w}, []string{shaA, shaB}, nil}
			said.verdict(taskmodel.ReviewOK, shaB, noon.Add(time.Hour))
		},
		"it has nothing to read": func(p *planned, _ *pushedWorld) { p.w.report.Report.Commits, p.w.record = nil, nil },
	} {
		t.Run(name, func(t *testing.T) {
			report := handOver(taskmodel.CommitRef{SHA: shaA})
			report.CreatedAt = noon
			p := newPlanned(&world{report: report, record: pr})
			p.l.named = false
			p.d.status = taskmodel.StatusReview
			said := &pushedWorld{world: p.w}
			p.Planner.Said = said
			set(p, said)
			p.handOver(t)
			assert.Empty(t, p.d.comments)
		})
	}
	later := noon.Add(time.Hour)
	two := &deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: []deliverymodel.PR{openPR(7, shaA), openPR(8, shaB)}}
	for name, refs := range map[string][]taskmodel.CommitRef{
		"only the first":  {{SHA: shaA}},
		"both":            {{SHA: shaA}, {SHA: shaB}},
		"none by its id":  nil,
		"one that is old": {{SHA: shaC}},
	} {
		t.Run("the other pull request is read, handed over: "+name, func(t *testing.T) {
			for kind, set := range map[string]func(p *planned, said *pushedWorld){
				"a record": func(p *planned, _ *pushedWorld) {
					p.w.stored = []*Record{{Repo: "acme/shop", SHA: shaB, CreatedAt: later}}
				},
				"a verdict": func(_ *planned, said *pushedWorld) { said.verdict(taskmodel.ReviewOK, shaB, later) },
				"right now": func(p *planned, _ *pushedWorld) {
					p.d.hold = &taskmodel.ReviewHold{SHA: shaB, ExpiresAt: utc.Now().Add(time.Hour)}
				},
			} {
				report := handOver(refs...)
				report.CreatedAt = noon
				p := newPlanned(&world{report: report, record: two})
				p.l.named = false
				p.d.status = taskmodel.StatusReview
				said := &pushedWorld{world: p.w}
				p.Planner.Said = said
				set(p, said)
				p.handOver(t)
				require.Len(t, p.d.comments, 1, kind)
				assert.Contains(t, p.d.comments[0], off, kind)
			}
		})
	}
	const c0 = "c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0c0"
	const a2, b2 = "a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2", "b3b3b3b3b3b3b3b3b3b3b3b3b3b3b3b3b3b3b3b3"
	old := func(pr deliverymodel.PR, head string) deliverymodel.PR { //nolint:gocritic // a test
		pr.OldHeads, pr.HeadSHA = []string{pr.HeadSHA}, head
		return pr
	}
	own := func(pr deliverymodel.PR) deliverymodel.PR { //nolint:gocritic // a test
		pr.Branch = "hero/DEMO-1"
		return pr
	}
	for name, tc := range map[string]struct {
		prs   []deliverymodel.PR
		line  []string          // commits, each made on the one before
		under map[string]string // a commit that another one was made on too
		read  []string
		quiet bool
		named []string // instead of both ends
		says  string
	}{
		"the second is made on the first, by a short id":          {prs: []deliverymodel.PR{openPR(7, shaA), openPR(8, shaB)}, line: []string{shaA, shaB}, read: []string{shaA}, named: []string{shaA, shaB[:7]}, says: "pull request #8 (" + shaB[:8] + ")"},
		"a forced push replaced the first, the second is read":    {prs: []deliverymodel.PR{own(old(openPR(7, shaA), a2)), openPR(8, shaB)}, read: []string{shaB}, says: "pull request #7 (" + a2[:8] + ")"},
		"a forced push replaced the first, its old end is read":   {prs: []deliverymodel.PR{old(openPR(7, shaA), a2), openPR(8, shaB)}, read: []string{shaA, shaB}, says: "pull request #7"},
		"a forced push kept only the commit below, which is read": {prs: []deliverymodel.PR{own(old(openPR(7, shaA), a2))}, line: []string{c0, a2}, under: map[string]string{c0: shaA}, read: []string{c0}, named: []string{c0, shaA}, says: "pull request #7"},
		"a short id that no pull request has":                     {prs: []deliverymodel.PR{openPR(7, shaA)}, read: []string{shaA}, named: []string{"c0ffee0"}},
		"by short ids, both read":                                 {prs: []deliverymodel.PR{openPR(7, shaA), openPR(8, shaB)}, read: []string{shaA, shaB}, quiet: true, named: []string{shaA[:7], shaB[:7]}},
		"only a commit that was pushed over, the new end is read": {prs: []deliverymodel.PR{own(old(openPR(7, shaA), a2))}, read: []string{a2}, quiet: true, named: []string{shaA}},
		"the first one moved on, the second is read":              {prs: []deliverymodel.PR{openPR(7, a2), openPR(8, shaB)}, line: []string{shaA, a2}, read: []string{shaB}},
		"both moved on, the second is read":                       {prs: []deliverymodel.PR{openPR(7, a2), openPR(8, b2)}, line: []string{shaA, a2}, read: []string{shaB}},
		"the first one moved on, both are read":                   {prs: []deliverymodel.PR{openPR(7, a2), openPR(8, shaB)}, line: []string{shaA, a2}, read: []string{a2, shaB}, quiet: true},
		"the second is made on the first, which is read":          {prs: []deliverymodel.PR{openPR(7, shaA), openPR(8, shaB)}, line: []string{shaA, shaB}, read: []string{shaA}},
		"a forced push replaced the first, both read":             {prs: []deliverymodel.PR{old(openPR(7, shaA), a2), openPR(8, shaB)}, read: []string{a2, shaB}, quiet: true},
		"a forced push replaced both, one read":                   {prs: []deliverymodel.PR{old(openPR(7, shaA), a2), old(openPR(8, shaB), b2)}, read: []string{b2}},
	} {
		t.Run("two are handed over, "+name, func(t *testing.T) {
			report := handOver(taskmodel.CommitRef{SHA: shaA}, taskmodel.CommitRef{SHA: shaB})
			if tc.named != nil {
				report = handOver()
				for _, sha := range tc.named {
					report.Report.Commits = append(report.Report.Commits, taskmodel.CommitRef{SHA: sha})
				}
			}
			report.CreatedAt = noon
			p := newPlanned(&world{report: report, record: &deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: tc.prs}})
			p.l.named = false
			p.d.status = taskmodel.StatusReview
			said := &pushedWorld{world: p.w}
			p.Planner.Said, p.Planner.Commits = said, branches{finder{p.w}, tc.line, tc.under}
			for _, sha := range tc.read {
				said.verdict(taskmodel.ReviewOK, sha, later)
			}
			p.handOver(t)
			if tc.quiet {
				assert.Empty(t, p.d.comments)
			} else {
				require.Len(t, p.d.comments, 1)
				assert.Contains(t, p.d.comments[0], tc.says)
			}
		})
	}
	t.Run("a review is there", func(t *testing.T) {
		p := newPlanned(&world{every: true, report: handOver(taskmodel.CommitRef{SHA: shaA}), record: pr})
		p.d.status = taskmodel.StatusReview
		p.handOver(t)
		p.handOver(t)
		assert.Empty(t, p.d.comments)
	})
}

// One review does not speak for another pull request, whoever asked for it.
func TestAMixedHandOverSaysWhatIsLeft(t *testing.T) {
	for name, tc := range map[string]struct {
		said  []*taskmodel.Comment
		named []taskmodel.CommitRef
		fixes []Fix
		says  string
	}{
		"what was sent back by hand is there unchanged": {
			said:  []*taskmodel.Comment{{CreatedAt: noon, Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: shaA}}},
			named: []taskmodel.CommitRef{{SHA: shaA}, {SHA: shaB}}, says: "has a verdict already",
		},
		"a fix of the other one is planned with it": {
			named: []taskmodel.CommitRef{{SHA: shaA}}, fixes: []Fix{{Repo: "acme/shop", SHA: shaB, PR: 8, Commits: []string{shaB}}}, says: "is off for the project",
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPushedWorld(t)
			w.every, w.said, w.record.Commits = false, tc.said, nil
			w.openPR(shaA)
			w.secondPR(shaB, 8, "patch-1")
			w.report, w.task.Status = handOver(tc.named...), taskmodel.StatusReview
			w.report.CreatedAt = noon.Add(time.Hour)
			p := w.planner()
			p.Said, p.GitHub, p.Commits = w, w, branches{finder{w.world}, nil, nil}
			p.Codex = func(context.Context, *taskmodel.Task, string) (bool, error) { return true, nil }
			d := newDesk("")
			k := &Worker{Planner: p, Pushed: w.pushed(), Effects: &Effects{Tasks: deskTasks{d}, Said: d}}
			in := &PlanInput{TenantID: "alice", Person: "alice", Fixes: tc.fixes}
			open, did, err := k.planOpen(t.Context(), w.task, in, true)
			require.NoError(t, err)
			require.Len(t, open, 1)
			assert.Equal(t, shaB, open[0].SHA)
			require.NoError(t, k.noReview(t.Context(), w.task, in, did))
			require.Len(t, d.comments, 1)
			assert.Contains(t, d.comments[0], "pull request #7 ("+shaA[:8]+")")
			assert.NotContains(t, d.comments[0], "#8")
			assert.Contains(t, d.comments[0], tc.says)
		})
	}
}

// The report names nothing, and what answers the back is on the default branch.
func TestAHandOverOfAPushedFixSaysNothing(t *testing.T) {
	w := newPushedWorld(t)
	w.onMain(shaB, "fix: rounding (DEMO-1)")
	w.report, w.task.Status = handOver(), taskmodel.StatusReview
	w.report.CreatedAt = noon.Add(time.Hour)
	p := w.planner()
	p.Said, p.GitHub = w, w
	d := newDesk("")
	k := &Worker{Planner: p, Pushed: w.pushed(), Effects: &Effects{Tasks: deskTasks{d}, Said: d}}
	in := &PlanInput{TenantID: "alice", Person: "alice", Fixes: []Fix{{Repo: "acme/shop", SHA: shaB, Commits: []string{shaB}}}}
	open, did, err := k.planOpen(t.Context(), w.task, in, true)
	require.NoError(t, err)
	require.Len(t, open, 1)
	require.NotEmpty(t, did.skipped)
	require.NoError(t, k.noReview(t.Context(), w.task, in, did))
	assert.Empty(t, d.comments)
}

// branches has one line of commits that is not on the default branch.
type branches struct {
	finder
	line  []string
	under map[string]string
}

func (b branches) Contains(_ context.Context, _, _, head, sha string) (bool, error) {
	if !gitsha.Full(sha) || head != "" && !gitsha.Full(head) {
		return false, errors.New("bad commit sha") // as the real one
	}
	i, j := slices.Index(b.line, sha), slices.Index(b.line, head)
	return sha == head || i >= 0 && i < j || head != "" && b.under[sha] == head, nil
}
