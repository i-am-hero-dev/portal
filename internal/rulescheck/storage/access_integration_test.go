//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/rulescheck"
	"iamhero.dev/internal/rulescheck/storage"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/faults"
)

// Access changes while the claim is still expiring silent tries.
func TestLease_AccessLostInsideAClaim(t *testing.T) {
	for name, lose := range map[string]func(*model.Runner) error{
		"token revoked or member removed": func(*model.Runner) error { return runner.ErrInvalidToken },
		"test jobs off":                   func(rn *model.Runner) error { rn.Status.TestJobs = false; return nil },
		"checkout removed":                func(rn *model.Runner) error { rn.Status.Checkouts = nil; return nil },
	} {
		t.Run(name, func(t *testing.T) {
			ses := dockermongo.OwnDatabase(t)
			plain := storage.New(ses)
			require.NoError(t, plain.EnsureIndexes(t.Context()))
			f, rn := on(t, plain), machine("alice")
			queued := f.queue(head, base)

			db := faults.NewMongo(t, dockermongo.SharedURI(t), ses.Collection("rules_checks").Database().Name())
			s := &rulescheck.Service{Jobs: storage.New(db.Session()), Every: time.Millisecond}
			now, lost := *rn, error(nil)
			db.Before("rules_checks", 1, func() { lost = lose(&now) })
			j, err := s.Lease(f.ctx, rn, time.Millisecond, func(context.Context) (*model.Runner, error) { return &now, lost })
			assert.Nil(t, j)
			require.Error(t, err)
			got := f.read(queued)
			assert.Equal(t, []any{proto.RulesWaiting, 0, int64(0)}, []any{got.State, got.Tries, got.Lease})
			assert.Nil(t, got.RunnerID)
		})
	}
}

func TestUntake_OnlyTheGrantItTook(t *testing.T) {
	f, rn := setup(t), machine("alice")
	f.queue(head, base)
	old := f.take(rn)
	f.silence()
	now := f.take(rn)
	require.NoError(t, f.Untake(f.ctx, old))
	assert.Equal(t, now.Lease, f.read(now).Lease, "the job was given out again")
	require.NoError(t, f.report(rn, now, proto.RulesRunning, ""))
	require.NoError(t, f.Untake(f.ctx, now))
	assert.Equal(t, proto.RulesRunning, f.read(now).State, "the machine knows of it")
}
