//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"
	"unsafe"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/audit/model"
	"iamhero.dev/internal/audit/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// requestBuffer hands out strings that share its memory, as c.Get, c.Params and
// c.FormValue do, and takes the memory back for the next request.
type requestBuffer struct{ parts [][]byte }

func (b *requestBuffer) str(s string) string {
	p := []byte(s)
	b.parts = append(b.parts, p)
	return unsafe.String(&p[0], len(p))
}

func (b *requestBuffer) nextRequest() {
	for _, p := range b.parts {
		for i := range p {
			p[i] = '#'
		}
	}
}

// change is a value of a caller's own type, as the danger mode audit writes.
type change struct {
	Mode string `bson:"mode"`
}

// The entry is written after the request ended, so it must not depend on the
// memory of the request, wherever in the entry the text sits.
func TestInsert_KeepsNothingOfTheRequestBuffer(t *testing.T) {
	ses := dockermongo.SharedSession(t, "test_audit_buffer")
	store := storage.NewMongoStorage(ses, zap.NewNop())

	const rows = 50
	for range rows {
		var b requestBuffer
		store.Insert(tenant.Set(context.Background(), b.str("alice")), &model.Audit{
			From:           change{Mode: b.str("ask")},
			To:             map[string]any{"path": b.str("notes/plan.md"), "tags": []string{b.str("home")}},
			ObjectResource: b.str("task"),
			ObjectAction:   model.ActionType(b.str("update")),
			UserID:         b.str("bob"),
			ObjectID:       b.str("DEMO-1"),
		})
		b.nextRequest()
	}

	type row struct {
		TenantID string `bson:"tenantID"`
		From     change `bson:"from"`
		To       struct {
			Path string   `bson:"path"`
			Tags []string `bson:"tags"`
		} `bson:"to"`
		ObjectResource string `bson:"objectResource"`
		ObjectAction   string `bson:"objectAction"`
		UserID         string `bson:"userID"`
		ObjectID       string `bson:"objectID"`
	}
	var got []row
	require.Eventually(t, func() bool {
		cur, err := ses.Collection("audit_logs").Find(context.Background(), map[string]any{})
		return err == nil && cur.All(context.Background(), &got) == nil && len(got) == rows
	}, 10*time.Second, 20*time.Millisecond)

	want := row{TenantID: "alice", From: change{Mode: "ask"}, ObjectResource: "task", ObjectAction: "update", UserID: "bob", ObjectID: "DEMO-1"}
	want.To.Path, want.To.Tags = "notes/plan.md", []string{"home"}
	for i := range got {
		require.Equal(t, want, got[i])
	}
}
