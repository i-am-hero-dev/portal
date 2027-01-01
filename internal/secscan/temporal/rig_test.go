package temporal

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"
	"go.uber.org/zap"

	llmmocks "iamhero.dev/internal/llm/mocks"
	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/mocks"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/service"
	"iamhero.dev/pkg/temporaltest"
	"iamhero.dev/pkg/tenant"
)

// alice matches a context of her tenant.
var alice = mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == "alice" })

// rig is a scanner and the mocks of one step of a test; step makes new ones.
type rig struct {
	t       *testing.T
	ctx     context.Context
	id      bson.ObjectID
	key     string // a sealed key of the path ids
	store   *mocks.Store
	reads   *mocks.Reads
	reports *mocks.Reports
	get     *mocks.Store_Get_Call
	git     *git
	now     time.Time
	told    int
	took    time.Duration // of the last scan, on the clock of Temporal
	scans   *service.Scanner
	asked   *asked
	allow   int // questions until the daily limit of reviews is used up, 0 = no limit
	log     logbook
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{
		t: t, ctx: tenant.Set(context.Background(), "alice"), id: bson.NewObjectID(),
		now:   time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC),
		asked: &asked{llm: llmmocks.NewClient(t), models: map[string][]string{}},
	}
	r.key, r.git = sealed(t, "one", r.id), newGit(t, r.id)
	r.scans = &service.Scanner{
		GitHub: r.git.gh, Now: func() time.Time { return r.now },
		Repos:   func(context.Context, bson.ObjectID) ([]string, error) { return []string{shop, site}, nil },
		Alive:   func(context.Context, bson.ObjectID) error { return nil },
		Changed: func(context.Context, bson.ObjectID) { r.told++ },
		Logger:  zap.NewNop(), Keys: keyring(t, "one"),
		PageURL: func(bson.ObjectID) string { return "https://example.com/projects/1" },
	}
	return r
}

// sealed is a key of the path ids, sealed as the scanner does it.
func sealed(t *testing.T, ring string, id bson.ObjectID) string {
	t.Helper()
	out, err := keyring(t, ring).Seal(strings.Repeat("0a", 32), "secscan.id_key", id.Hex())
	require.NoError(t, err)
	return out
}

// on is a scan that is on, with shop and site read up to these commits, "" = never.
func (r *rig) on(shopAt, siteAt string) *model.Scan {
	return &model.Scan{
		TenantID: "alice", ProjectID: r.id, EveryDays: 7, Version: 1, IDKey: r.key,
		Repos: checkpoints(shopAt, siteAt),
	}
}

func checkpoints(shopAt, siteAt string) []model.Checkpoint {
	var out []model.Checkpoint
	if shopAt != "" {
		out = append(out, model.Checkpoint{Repo: shop, SHA: sha(shopAt)})
	}
	if siteAt != "" {
		out = append(out, model.Checkpoint{Repo: site, SHA: sha(siteAt)})
	}
	return out
}

// step begins a scan a week later with new mocks; s is what Get returns, nil = no Get.
func (r *rig) step(s *model.Scan) {
	r.now = r.now.AddDate(0, 0, 7)
	r.store, r.reads, r.reports = mocks.NewStore(r.t), mocks.NewReads(r.t), mocks.NewReports(r.t)
	r.scans.Store, r.scans.Reports, r.get = r.store, r.reports, nil
	if s != nil {
		r.holds(s)
	}
}

// holds is what Get returns from here on.
func (r *rig) holds(s *model.Scan) {
	if r.get == nil {
		r.get = r.store.EXPECT().Get(alice, r.id)
	}
	r.get.Return(s, nil)
}

func (r *rig) input() secscan.Input {
	return secscan.Input{TenantID: "alice", ProjectID: r.id.Hex()}
}

// scan runs the whole workflow and returns the result that it offered to the store.
func (r *rig) scan() *model.Result {
	r.t.Helper()
	require.NoError(r.t, r.runIn(temporaltest.NewEnv()))
	return r.result()
}

// runIn runs the whole workflow and returns how it ended.
func (r *rig) runIn(env *testsuite.TestWorkflowEnvironment) error {
	acts := &Activities{Scanner: r.scans}
	if r.scans.CanAsk {
		acts.Reader = r.reader()
	}
	Register(env, acts)
	began := env.Now()
	env.ExecuteWorkflow(WorkflowName, r.input())
	require.True(r.t, env.IsWorkflowCompleted())
	r.took = env.Now().Sub(began)
	return env.GetWorkflowError()
}
