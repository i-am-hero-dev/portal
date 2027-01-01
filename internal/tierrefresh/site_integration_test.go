//go:build integration

package tierrefresh_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/mock"

	tiermocks "iamhero.dev/internal/tasktier/mocks"
	wiremocks "iamhero.dev/internal/tasktier/wire/mocks"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"
	"go.uber.org/zap"

	agentmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/ghinstall"
	githubapp "iamhero.dev/internal/github"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/tasktier"
	tiersvc "iamhero.dev/internal/tasktier/service"
	tierwire "iamhero.dev/internal/tasktier/wire"
	"iamhero.dev/internal/tierrefresh"
	"iamhero.dev/pkg/temporaltest"
	"iamhero.dev/pkg/tenant"
)

const repo = "acme/app"

var (
	shaA = strings.Repeat("a", 40)
	shaB = strings.Repeat("b", 40)
	shaC = strings.Repeat("c", 40)
)

// fakeGitHub is GitHub for acme/app: one installation (42), a default branch.
type fakeGitHub struct {
	mu     sync.Mutex
	calls  int
	head   string
	tier   string
	refuse func(w http.ResponseWriter) bool // answers instead, when it returns true
	onHead func()                           // runs once, after the head was read
}

func (g *fakeGitHub) push(sha, tier string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.head, g.tier = sha, tier
}

func (g *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.calls++
	head, tier, refuse := g.head, g.tier, g.refuse
	g.mu.Unlock()
	if refuse != nil && refuse(w) {
		return
	}
	switch r.URL.Path {
	case "/repos/acme/app/installation":
		_, _ = w.Write([]byte(`{"id":42}`))
	case "/app/installations/42/access_tokens":
		_, _ = w.Write([]byte(`{"token":"ghs_x","expires_at":"2099-01-01T00:00:00Z"}`))
	case "/repos/acme/app":
		_, _ = w.Write([]byte(`{"default_branch":"main"}`))
	case "/repos/acme/app/git/ref/heads/main":
		_, _ = fmt.Fprintf(w, `{"object":{"sha":%q}}`, head)
		g.mu.Lock()
		then := g.onHead
		g.onHead = nil
		g.mu.Unlock()
		if then != nil {
			then()
		}
	case "/repos/acme/app/contents/.iamhero/tier.yaml":
		body := base64.StdEncoding.EncodeToString([]byte("tiers:\n  - name: " + tier + "\n"))
		_, _ = fmt.Fprintf(w, `{"type":"file","encoding":"base64","content":%q}`, body)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// installs says which tenants installation 42 is bound to.
type installs []string

func (i installs) MayUse(_ context.Context, _ int64, _ string, use *ghinstall.Use) error {
	if !slices.Contains(i, use.TenantID) {
		return ghinstall.ErrNotBound
	}
	return nil
}

type site struct {
	t        *testing.T
	gh       *fakeGitHub
	stores   *tierStores
	projects *projectStores
	rows     *wiremocks.DefaultRows
	routes   *wiremocks.TenantRoutes
	tiers    *tiersvc.Service
	reads    tasktier.Reads
	told     []string // tenants whose open pages were woken
	activity *tierrefresh.Activity
	pid      map[string]bson.ObjectID // tenant → its project with acme/app
}

func newSite(t *testing.T, bound installs, tenants ...string) *site {
	t.Helper()
	s := &site{t: t, gh: &fakeGitHub{head: shaA, tier: "old"}, stores: newTierStores(), projects: newProjectStores(), pid: map[string]bson.ObjectID{}}
	s.rows, s.routes = s.projects.wire(t)
	srv := httptest.NewServer(s.gh)
	t.Cleanup(srv.Close)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	b64 := base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	app, err := githubapp.NewAppClient("123", b64, bound)
	require.NoError(t, err)
	app.APIURL = srv.URL
	s.reads = s.stores.readsMock(t)
	repos := tierwire.ProjectReposOver(s.rows, s.routes)
	writer := tiermocks.NewTaskWriter(t)
	writer.EXPECT().ApplyActualOnce(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(false, nil).Maybe()
	s.tiers, err = tiersvc.New(tiersvc.Config{Sets: s.stores.setsMock(t), Reads: s.reads, Repos: repos, RepoFiles: true, Tasks: writer, Logger: zap.NewNop()})
	require.NoError(t, err)
	refresher, err := tiersvc.NewRefresher(tiersvc.RefresherConfig{
		Reads: s.reads, Repos: repos, Files: githubapp.TierFiles{App: app}, Logger: zap.NewNop(),
		Changed: func(_ context.Context, tenantID string, _ bson.ObjectID) { s.told = append(s.told, tenantID) },
	})
	require.NoError(t, err)

	all := make([]*projectmodel.Project, 0, len(tenants))
	for _, id := range tenants {
		pid := bson.NewObjectID()
		s.pid[id] = pid
		all = append(all, &projectmodel.Project{ID: pid, TenantID: id})
		s.projects.insert(tenant.Set(context.Background(), id),
			&agentmodel.Route{ProjectID: pid, Kind: agentmodel.RouteGitRemote, Pattern: "github.com/" + repo})
	}
	s.activity = &tierrefresh.Activity{Uses: s.uses(all), Tiers: refresher, Log: zap.NewNop()}
	return s
}

// uses is who takes tiers from which repo, among the given projects.
func (s *site) uses(all []*projectmodel.Project) *tierwire.RepoUses {
	projects := wiremocks.NewAllProjects(s.t)
	projects.EXPECT().ListAllProjects(mock.Anything).Return(all, nil).Maybe()
	return tierwire.NewRepoUsesOver(s.rows, s.routes, projects)
}

func (s *site) env() *testsuite.TestWorkflowEnvironment {
	env := temporaltest.NewEnv()
	tierrefresh.Register(env, s.activity)
	return env
}

func (s *site) refresh() {
	s.t.Helper()
	env := s.env()
	env.ExecuteWorkflow(tierrefresh.WorkflowName, repo)
	require.NoError(s.t, env.GetWorkflowError())
}

func (s *site) row(id string) *tasktier.RepoRead {
	s.t.Helper()
	row, err := s.reads.Get(tenant.Set(context.Background(), id), s.pid[id])
	require.NoError(s.t, err)
	return row
}

func (s *site) tierOf(id string) []string {
	if v := s.row(id).LastValid; v != nil {
		return v.Tiers.Names()
	}
	return nil
}
