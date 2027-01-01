//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestRunsAnother(t *testing.T) {
	const p1, p2 = "tok#7-100-5", "tok#7-200-6"
	for name, tc := range map[string]struct {
		callers []string // where session two ran
		pid     int      // where it runs now, 0: it did not say
		closed  bool
		person  string
		want    bool
	}{
		"open in it":                 {callers: []string{p1}, pid: 100, want: true},
		"open, and did not say":      {callers: []string{p1}, want: true},
		"closed":                     {callers: []string{p1}, pid: 100, closed: true},
		"went on in a newer process": {callers: []string{p1, p2}, pid: 200},
		"back in it":                 {callers: []string{p2, p1}, pid: 100, want: true},
		"in another process":         {callers: []string{p2}, pid: 200},
		"of another person":          {callers: []string{p1}, pid: 100, person: "bob"},
	} {
		t.Run(name, func(t *testing.T) {
			store := storage.NewMongoStorage(dockermongo.OwnDatabase(t))
			ctx := tenant.Set(context.Background(), "alice")
			of := ctx
			if tc.person != "" {
				of = tenant.Set(context.Background(), tc.person)
			}
			for _, c := range tc.callers {
				u := &model.SessionUpdate{SessionID: "two", TokenID: "tok", MCPCaller: c, At: utc.Now()}
				if tc.pid != 0 {
					u.Process = &model.Process{PID: tc.pid}
				}
				if tc.closed {
					u.EndedAt, u.Closed = &u.At, true
				}
				require.NoError(t, store.ApplySession(of, u))
			}
			require.NoError(t, store.ApplySession(ctx, &model.SessionUpdate{SessionID: "one", TokenID: "tok", MCPCaller: p1, At: utc.Now()}))
			got, err := store.RunsAnother(ctx, p1, "one")
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
