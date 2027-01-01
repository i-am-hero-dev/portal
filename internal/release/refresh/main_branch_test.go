package refresh_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	releasemocks "iamhero.dev/internal/release/mocks"
	"iamhero.dev/internal/release/model"
)

// mainBranch is what GitHub knows of main of acme/app: the commits after production "0".
type mainBranch struct {
	branch release.Branch
	pushed []string // heads the webhook has not told yet
	checks map[string][]model.Check
	clean  map[string]bool // merges without changes of their own
	merges int             // how often a merge was looked into
	files  map[string][]string
	cut    map[string]bool // GitHub did not list all files
	asked  []string        // the commits whose files were asked for
	noFile error
	lists  map[string]string // by commit: its list of what is not deployed
	noList error
	built  map[string][]string // the commits a commit is built on
	err    error
	// checked are the commits whose checks were asked for.
	checked []string
	asks    func(sha string) // called before GitHub answers
	silent  string           // GitHub does not answer about the checks of this commit
}

// github is GitHub that answers alice about that branch.
func (f *mainBranch) github(t *testing.T) *releasemocks.GitHub {
	anything := mock.Anything
	repo := releasemocks.NewRepo(t)
	repo.EXPECT().Since(anything, anything, model.MaxCommits).RunAndReturn(f.since).Maybe()
	repo.EXPECT().History(anything, anything, model.MaxShipped).RunAndReturn(f.history).Maybe()
	repo.EXPECT().CleanMerge(anything, anything, anything, anything).RunAndReturn(f.cleanMerge).Maybe()
	repo.EXPECT().Files(anything, anything).RunAndReturn(f.changed).Maybe()
	repo.EXPECT().ReadFile(anything, anything, anything).RunAndReturn(f.readList).Maybe()
	repo.EXPECT().Checks(anything, anything).RunAndReturn(f.checksOf).Maybe()
	gh := releasemocks.NewGitHub(t)
	gh.EXPECT().Open(anything, "alice", project, "acme/app").RunAndReturn(
		func(context.Context, string, bson.ObjectID, string) (release.Repo, error) { return repo, f.err }).Maybe()
	return gh
}

func (f *mainBranch) since(context.Context, string, int) (*release.Branch, error) {
	return &f.branch, nil
}
func (f *mainBranch) history(_ context.Context, s string, _ int) ([]string, error) {
	return append([]string{s}, f.built[s]...), nil
}
func (f *mainBranch) cleanMerge(_ context.Context, s string, _ []string, ancestor string) (bool, error) {
	f.merges++
	if ancestor != sha("0") {
		return false, errors.New("no common ancestor")
	}
	return f.clean[s], nil
}
func (f *mainBranch) changed(_ context.Context, s string) (files []string, all bool, err error) {
	f.asked = append(f.asked, s[:1])
	return f.files[s], !f.cut[s], f.noFile
}
func (f *mainBranch) readList(_ context.Context, s, path string) (body []byte, found bool, err error) {
	if path != model.DeployPathsFile {
		return nil, false, errors.New("another file: " + path)
	}
	list, found := f.lists[s]
	return []byte(list), found, f.noList
}
func (f *mainBranch) checksOf(_ context.Context, s string) ([]model.Check, error) {
	f.checked = append(f.checked, s)
	if f.asks != nil {
		f.asks(s)
	}
	if s == f.silent {
		return nil, errors.New("bad gateway")
	}
	return f.checks[s], nil
}

func newBranch() *mainBranch { return &mainBranch{checks: map[string][]model.Check{}} }

// add puts a commit on main.
func (f *mainBranch) add(letter, message string) { f.addSHA(sha(letter), message) }

func (f *mainBranch) addSHA(id, message string) {
	parent := sha("0")
	if n := len(f.branch.Commits); n > 0 {
		parent = f.branch.Commits[n-1].SHA
	}
	f.branch.Commits = append(f.branch.Commits, release.BranchCommit{SHA: id, Message: message, Parents: []string{parent}})
	f.branch.Name, f.branch.Head, f.branch.Known, f.branch.Total = "main", id, true, len(f.branch.Commits)
	f.pushed = append(f.pushed, id)
	f.checks[id] = []model.Check{{Name: "tests", Status: "completed", Conclusion: "success"}}
}
