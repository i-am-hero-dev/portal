//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// The calls of a session are whole only when it is kept without a hole to the end of
// its agent: a computer that went away, or lost the agent, may have missed some.
func TestSessionCalls_WhetherTheyAreWhole(t *testing.T) {
	ses, owner := dockermongo.PackageDatabase(t), "tenant-"+bson.NewObjectID().Hex()
	ctx := tenant.Set(context.Background(), owner)
	row := func(seq int, kind, payload string) bson.M {
		return bson.M{"kind": kind, "key": kind + payload, "seq": seq, "payload": payload}
	}
	exited := row(3, "exited", `{"kind":"exited"}`)
	for name, c := range map[string]struct {
		rows  []any
		whole bool
	}{
		"to the end of the agent": {[]any{row(1, "tool_use", "{}"), row(2, "tool_result", "{}"), exited}, true},
		"no end":                  {[]any{row(1, "tool_use", "{}"), row(2, "tool_result", "{}")}, false},
		"a hole":                  {[]any{row(1, "tool_use", "{}"), exited}, false},
		"a lost connection":       {[]any{row(1, "tool_use", "{}"), row(2, "tool_result", "{}"), row(3, "exited", `{"kind":"exited","detached":true}`)}, false},
		"nothing at all":          {nil, false},
	} {
		run := bson.NewObjectID()
		for _, e := range c.rows {
			seq := e.(bson.M)["seq"]
			_, err := ses.Collection("runner_session_events").InsertOne(ctx, bson.M{"tenantID": owner, "runID": run, "leaseEpoch": 1,
				"confirmed": seq, "first": seq, "keys": bson.A{e.(bson.M)["key"]}, "events": bson.A{e}})
			require.NoError(t, err)
		}
		_, whole, err := storage.NewSessionStore(ses).SessionCalls(ctx, run, 0, 0)
		require.NoError(t, err, name)
		assert.Equal(t, c.whole, whole, name)
	}
}
