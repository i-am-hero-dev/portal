package temporal

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/mocks"
)

const shop, site = "acme/shop", "acme/site"

// scanLimit is how many commits one scan asks a range for at most.
const scanLimit = 2000

func sha(c string) string { return strings.Repeat(c, 40) }

// git is GitHub as a test declares it: one answer for each request. A request that no test
// declared fails; a new answer to the same request replaces the one before.
type git struct {
	gh      *mocks.GitHub
	repos   map[string]*mocks.Repo
	set     map[string]*mock.Call // the answer in force, by request
	commits map[string]*secscan.Commit
	mu      sync.Mutex
	reads   []string
}

// newGit has two repos with one commit each, a in shop and x in site.
func newGit(t *testing.T, id bson.ObjectID) *git {
	g := &git{gh: mocks.NewGitHub(t), repos: map[string]*mocks.Repo{}, set: map[string]*mock.Call{}, commits: map[string]*secscan.Commit{}}
	for name, head := range map[string]string{shop: "a", site: "x"} {
		g.repos[name] = mocks.NewRepo(t)
		g.opens(id, name, g.repos[name], nil)
		g.head(name, head)
	}
	return g
}

// forget takes back the answer to a request, so that the next one is the only one.
func (g *git) forget(request string) {
	if c := g.set[request]; c != nil {
		c.Unset()
		delete(g.set, request)
	}
}

func (g *git) opens(id bson.ObjectID, name string, repo secscan.Repo, err error) {
	g.forget("open " + name)
	c := g.gh.EXPECT().OpenScan(mock.Anything, "alice", id, name).Return(repo, err).Maybe()
	g.set["open "+name] = c
}

func (g *git) head(repo, c string) {
	g.forget("head " + repo)
	call := g.repos[repo].EXPECT().Head(mock.Anything).Return(sha(c), nil).Maybe()
	g.set["head "+repo] = call
}

func (g *git) between(repo, from, head string, shas []string, total int, known bool, err error) {
	request := "between " + repo + from + head
	g.forget(request)
	call := g.repos[repo].EXPECT().Between(mock.Anything, sha(from), sha(head), scanLimit).Return(shas, total, known, err).Maybe()
	g.set[request] = call
}

// commit declares what GitHub gives for a commit; then, if any, happens while it is read, once.
func (g *git) commit(repo, c string, give *secscan.Commit, err error, then func()) {
	request := "commit " + repo + c
	g.forget(request)
	call := g.repos[repo].EXPECT().Commit(mock.Anything, sha(c)).Return(give, err)
	call.Maybe()
	call.Run(func(context.Context, string) {
		g.mu.Lock()
		g.reads = append(g.reads, c)
		run := then
		then = nil
		g.mu.Unlock()
		if run != nil {
			run()
		}
	})
	g.set[request] = call.Call
}

// lists declares the commits that head has and from has not.
func (r *rig) lists(repo, from, head string, commits ...string) {
	out := shas(commits)
	r.git.between(repo, from, head, out, len(out), true, nil)
}

// gone declares that the repo has no commit from any more.
func (r *rig) gone(repo, from, head string) { r.git.between(repo, from, head, nil, 0, false, nil) }

func (r *rig) listFails(repo, from, head string, err error) {
	r.git.between(repo, from, head, nil, 0, false, err)
}

// stands declares whether a commit is in the branch.
func (r *rig) stands(repo, c string, is bool, err error) {
	request := "stands " + repo + c
	r.git.forget(request)
	call := r.git.repos[repo].EXPECT().Stands(mock.Anything, sha(c)).Return(is, err).Maybe()
	r.git.set[request] = call
}

// against declares what a merge of shop changed against its second parent.
func (r *rig) against(c string, give *secscan.Commit, err error) {
	request := "against " + c
	r.git.forget(request)
	call := r.git.repos[shop].EXPECT().Against(mock.Anything, sha("2"), sha(c)).Return(give, err).Maybe()
	r.git.set[request] = call
}

// text declares a whole file of shop; the first failures requests for it get failure.
func (r *rig) text(blob, content string, failures int, failure error) {
	request := "text " + blob
	r.git.forget(request)
	repo := r.git.repos[shop].EXPECT()
	if failures > 0 {
		repo.Text(mock.Anything, blob).Return("", failure).Times(failures)
	}
	r.git.set[request] = repo.Text(mock.Anything, blob).Return(content, nil).Maybe()
}

// push adds a commit to a repo, the new head; line is its one added line. The caller may
// change the commit that it gets back.
func (r *rig) push(repo, c, line string) *secscan.Commit {
	give := &secscan.Commit{All: true, Files: []secscan.File{{Path: c + ".go", Patch: "@@ -0,0 +1 @@\n+" + line, Added: 1}}}
	r.git.commits[sha(c)] = give
	r.git.head(repo, c)
	r.git.commit(repo, c, give, nil, nil)
	r.stands(repo, c, true, nil)
	return give
}

// merge adds a merge: files is what it changed against its first parent, and against
// what it changed against the second.
func (r *rig) merge(c string, files, against []secscan.File) {
	*r.push(shop, c, "x") = secscan.Commit{All: true, Parents: []string{sha("1"), sha("2")}, Files: files}
	r.against(c, &secscan.Commit{All: true, Files: against}, nil)
}

// adds is a file with some added lines, the first of which has this number.
func adds(path string, no int, lines ...string) secscan.File {
	return secscan.File{Path: path, Added: len(lines), Patch: "@@ -0,0 +" + strconv.Itoa(no) + " @@\n+" + strings.Join(lines, "\n+")}
}
