//go:build integration

package storage_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/rulescheck"
	"iamhero.dev/internal/rulescheck/storage"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var head, base = strings.Repeat("a1", 20), strings.Repeat("b2", 20)

func TestMain(m *testing.M) { os.Exit(dockermongo.Main(m)) }

type fixture struct {
	*storage.Mongo
	t   *testing.T
	s   *rulescheck.Service
	ctx context.Context
	now time.Time
}

func setup(t *testing.T) *fixture {
	t.Helper()
	store := storage.New(dockermongo.OwnDatabase(t))
	require.NoError(t, store.EnsureIndexes(context.Background()))
	return on(t, store)
}

func on(t *testing.T, store *storage.Mongo) *fixture {
	return &fixture{Mongo: store, t: t, s: &rulescheck.Service{Jobs: store, Every: time.Millisecond},
		ctx: tenant.Set(context.Background(), "acme"), now: utc.Now()}
}

func (f *fixture) queue(head, base string) *rulescheck.Job {
	f.t.Helper()
	j, err := f.s.Queue(f.ctx, &rulescheck.Job{OwnerID: "alice", Repo: "acme/shop", Number: 3, Head: head, Base: base})
	require.NoError(f.t, err)
	return j
}

func machine(owner string) *model.Runner {
	return &model.Runner{ID: bson.NewObjectID(), TenantID: "acme", OwnerID: owner,
		Status: model.Status{TestJobs: true, Checkouts: []model.Checkout{{Repo: "acme/shop"}}}}
}

// same reads the machine again and finds it unchanged.
func same(rn *model.Runner) rulescheck.Current {
	return func(context.Context) (*model.Runner, error) { return rn, nil }
}

// take is a claim at the fixture's time, nil when there is no job.
func (f *fixture) take(rn *model.Runner) *rulescheck.Job {
	f.t.Helper()
	j, err := f.Take(f.ctx, rn, []string{"acme/shop"}, f.now)
	if err != nil {
		require.ErrorIs(f.t, err, rulescheck.ErrNoJob)
		return nil
	}
	return j
}

func (f *fixture) silence() { f.now = f.now.Add(rulescheck.Silence + time.Second) }

func (f *fixture) report(rn *model.Runner, j *rulescheck.Job, state, text string) error {
	r := &proto.RulesReport{Lease: j.Lease, State: state}
	switch state {
	case proto.RulesError:
		r.Reason = text
	case proto.RulesFindings:
		r.Findings = text
	}
	return f.Report(f.ctx, rn, j.ID, r, f.now)
}

// read is the job as it is stored: queueing it again changes nothing.
func (f *fixture) read(j *rulescheck.Job) *rulescheck.Job { return f.queue(j.Head, j.Base) }
