package refresh_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
)

// deploys expects the marker of a release of acme/app at the letter.
func (s *site) deploys(repo, letter string) {
	s.releasedBy(project)
	s.lines.EXPECT().SetProduction(mock.Anything, project, "acme/app", sha(letter), mock.Anything).Return(nil).Once()
	n, err := s.svc.Deployed(alice(), repo, sha(letter))
	require.NoError(s.t, err)
	assert.Equal(s.t, 1, n)
}

func TestRelease_FromTheMarkerToTheAnswer(t *testing.T) {
	assert.Contains(t, newSite(t, records{}).state().Answer.Blocked.Detail, "not known yet")

	s := newSite(t, records{})
	s.deploys("Acme/App", "0")
	assert.Equal(t, []string{"acme/app"}, s.started)
	r := records{line: stored{lineAt("0")}, tasks: demoTasks()}
	r.line.Checks = nil
	assert.Contains(t, newSite(t, r).state().Answer.Blocked.Detail, "being read")

	gh := newBranch()
	gh.add("a", "feat: one (DEMO-1)\n\nmentions DEMO-2 in the body")
	gh.add("b", "feat: two\n\nfor DEMO-2")
	gh.add("c", "fix: more of one (DEMO-1)")
	got, a := reread(t, &r, gh)
	assert.Empty(t, got)
	assert.Equal(t, release.ReasonNoReview, a.Blocked.Reason)

	s = newSite(t, r)
	s.lines.EXPECT().SetChecks(mock.Anything, project, []string{"tests"}, "").Return(nil).Once()
	_, err := s.svc.SetChecks(alice(), project, []string{" tests ", "tests", ""})
	require.NoError(t, err)
	r.line.Checks = []string{"tests"}

	r.verdicts = []*taskmodel.Comment{ok("DEMO-1", "a")}
	got, a = reread(t, &r, gh)
	assert.Equal(t, "a", got)
	assert.Equal(t, []string{"DEMO-2"}, a.Blocked.Tasks)

	r.verdicts = append(r.verdicts, verdict("DEMO-2", taskmodel.ReviewOK, "bbbbbbbb"))
	a = offers(t, r, "b")
	assert.Equal(t, sha("c"), a.Blocked.Commit.SHA, "the ok of the task is about an earlier commit")

	r.verdicts = append(r.verdicts, ok("DEMO-1", "c"))
	gh.checks[sha("c")] = []model.Check{passed("build", "success")}
	got, a = reread(t, &r, gh)
	assert.Equal(t, "b", got)
	assert.Equal(t, "tests did not run", a.Checks.Detail)

	// The next deploy: nothing from before it is offered.
	s = newSite(t, r)
	s.deploys("acme/app", "b")
	r.line.Production = sha("b")
	now := newSite(t, r).state().Answer
	assert.Nil(t, now.Candidate)
	assert.Contains(t, now.Blocked.Detail, "being read")
}

func TestRelease_SquashMergeAndMergedTask(t *testing.T) {
	d := recordOf("DEMO-7", deliverymodel.PR{Repo: "Acme/App", Number: 12, State: deliverymodel.PRMerged, MergeSHA: sha("a"), HeadSHA: sha("e")})
	d.Commits = []deliverymodel.Commit{{Repo: "acme/app", SHA: sha("a"), OnDefault: true}}
	// The ok that a merge of tasks brought along is left out by the storage.
	r := records{line: stored{lineAt("0")}, tasks: []*taskmodel.Task{task("DEMO-7")}, delivery: []deliverymodel.Delivery{d}}
	gh := newBranch()
	gh.add("a", "Faster lists (#12)")
	got, a := reread(t, &r, gh)
	assert.Empty(t, got)
	assert.Equal(t, []string{"DEMO-7"}, a.Blocked.Tasks)

	r.verdicts = []*taskmodel.Comment{ok("DEMO-7", "e")}
	st := newSite(t, r).state()
	require.NotNil(t, st.Answer.Candidate)
	assert.Equal(t, sha("a"), st.Answer.Candidate.SHA)
	assert.Equal(t, []release.Merge{{TaskKey: "DEMO-7", SHA: sha("a"), Head: sha("e")}}, st.Merges, "who checks an ok sees what it accepts")
}

func TestRelease_OtherTenantsAndAreas(t *testing.T) {
	s := newSite(t, records{})
	s.releasedBy(project)
	limited := areascope.With(alice(), &areascope.Scope{ProjectIDs: []bson.ObjectID{bson.NewObjectID()}})
	n, err := s.svc.Deployed(limited, "acme/app", sha("0"))
	require.NoError(t, err)
	assert.Zero(t, n, "a token of another area does not say what is on production")
	assert.Empty(t, s.started)

	other := newSite(t, records{})
	st, err := other.svc.Candidate(tenant.Set(context.Background(), "bob"), project)
	require.NoError(t, err)
	assert.Nil(t, st.Line)
	bobs := mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == "bob" })
	other.lines.AssertCalled(t, "Get", bobs, project)
	_, err = s.svc.Deployed(alice(), "https://x", sha("0"))
	require.Error(t, err)
}

func TestRelease_EventsAndProblems(t *testing.T) {
	s := newSite(t, records{})
	s.all.EXPECT().AddHead(mock.Anything, "acme/app", sha("a")).Return(false, nil).Once()
	s.svc.Pushed(alice(), "acme/app", sha("a"))
	assert.Empty(t, s.started, "nobody releases this repo")

	r := records{line: stored{lineAt("0")}}
	r.line.Checks = nil
	gh := newBranch()
	gh.add("a", "chore: x")
	r.line = read(t, r, gh)
	s = newSite(t, r)
	s.all.EXPECT().CheckFinished(mock.Anything, "acme/app", sha("f"), "tests").Return(false, nil).Once()
	s.svc.Checked(alice(), "Acme/App", sha("f"), "tests")
	assert.Empty(t, s.started, "a check of a commit that is not on main")
	s.all.EXPECT().CheckFinished(mock.Anything, "acme/app", sha("a"), "tests").Return(false, nil).Once()
	s.svc.Checked(alice(), "Acme/App", sha("a"), "tests")
	assert.Empty(t, s.started, "nobody requires this check yet")
	s.lines.EXPECT().SetChecks(mock.Anything, project, []string{"tests"}, "").Return(nil).Once()
	_, err := s.svc.SetChecks(alice(), project, []string{"tests"})
	require.NoError(t, err)
	assert.Len(t, s.started, 1, "it may have finished already")

	s.started, r.line.Checks = nil, []string{"tests"}
	s.all.EXPECT().CheckFinished(mock.Anything, "acme/app", sha("a"), "tests").Return(true, nil).Once()
	s.all.EXPECT().AddHead(mock.Anything, "acme/app", sha("a")).Return(true, nil).Once()
	s.svc.Checked(alice(), "Acme/App", sha("a"), "tests")
	s.svc.Pushed(alice(), "Acme/App", sha("a"))
	assert.Equal(t, []string{"acme/app", "acme/app"}, s.started)

	// A failed read writes the problem alone, so the last good read stays.
	gh.err = assert.AnError
	require.ErrorIs(t, failedRead(t, r, gh, "tries again"), assert.AnError)
	gh.err = release.ErrNoAccess
	require.NoError(t, failedRead(t, r, gh, "cannot read this repo"), "a retry would not help")
	gh.err = nil
	r.line.Problem = "GitHub is down"
	l := read(t, r, gh)
	assert.WithinDuration(t, time.Now(), l.ReadAt, time.Minute)
}

// failedRead expects a read that stores the problem and nothing else.
func failedRead(t *testing.T, r records, gh *mainBranch, problem string) error {
	t.Helper()
	s, saved := readStep(t, r, gh)
	said := mock.MatchedBy(func(p string) bool { return assert.Contains(t, p, problem) })
	s.lines.EXPECT().SaveProblem(mock.Anything, project, said).Return(nil).Once()
	err := s.activity(gh.github(t), demoProjects(t)).Read(context.Background(), "acme/app")
	assert.Nil(t, saved())
	return err
}

// A push of three commits: only the last one was ever main.
func TestRelease_OnlyHeadsOfMainCount(t *testing.T) {
	r := records{line: stored{lineAt("0")}, tasks: demoTasks(), verdicts: []*taskmodel.Comment{ok("DEMO-1", "a")}}
	gh := newBranch()
	gh.add("a", "feat: one (DEMO-1)")
	gh.add("b", "chore: no task")
	gh.pushed = gh.pushed[1:]
	got, _ := reread(t, &r, gh)
	assert.Empty(t, got, "a was not a head of main")
	assert.Equal(t, []model.Check(nil), r.line.Commits[0].Checks, "so its checks are not asked for")

	s := newSite(t, r)
	s.all.EXPECT().AddHead(mock.Anything, "acme/app", sha("a")).Return(true, nil).Once()
	s.svc.Pushed(alice(), "acme/app", sha("a"))
	assert.Equal(t, []string{"acme/app"}, s.started)
	gh.pushed = []string{sha("a")}
	got, _ = reread(t, &r, gh)
	assert.Equal(t, "a", got)
}
