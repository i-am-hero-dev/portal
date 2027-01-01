//go:build night

package runnercli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The opt-in Claude test uses the real fenced approval store, even though
// the rest of its hub is simulated to drop a specific event ACK.
func approvalReceiver(t *testing.T, r *proto.Run, session string) http.HandlerFunc {
	t.Helper()
	receiver, _ := sessionReceiver(t, r, session)
	return receiver
}

func sessionReceiver(t *testing.T, r *proto.Run, session string) (receive http.HandlerFunc, readPage func() model.SessionPage) {
	t.Helper()
	db := dockermongo.OwnDatabase(t)
	rn := &model.Runner{ID: bson.NewObjectID(), TenantID: "test", OwnerID: "alice"}
	id, err := bson.ObjectIDFromHex(r.ID)
	require.NoError(t, err)
	now := utc.Now()
	runs := storage.NewRunStorage(db)
	require.NoError(t, runs.Create(t.Context(), &model.Run{ID: id, RunnerID: &rn.ID, TenantID: rn.TenantID, OwnerID: rn.OwnerID, KeeperSession: true, SessionID: session, LeaseEpoch: r.LeaseEpoch, LastBeatAt: &now, State: model.RunRunning}))
	store := storage.NewSessionStore(db)
	require.NoError(t, store.EnsureIndexes(t.Context()))
	svc := service.SessionApprovals{Runs: runs, Store: store}
	events := service.SessionEvents{Runs: runs, Store: store}
	return func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == fmt.Sprintf(proto.PathSessionEventsFmt, r.ID) {
				var b proto.SessionBatch
				if json.NewDecoder(req.Body).Decode(&b) != nil {
					http.Error(w, "bad batch", http.StatusBadRequest)
					return
				}
				ack, e := events.Ingest(proto.WithLeaseEpoch(req.Context(), r.LeaseEpoch), rn, r.ID, b)
				if e != nil {
					t.Error(e)
					http.Error(w, e.Error(), http.StatusConflict)
					return
				}
				if e = json.NewEncoder(w).Encode(ack); e != nil {
					t.Error(e)
				}
				return
			}
			var q proto.ApprovalExchange
			if json.NewDecoder(req.Body).Decode(&q) != nil {
				http.Error(w, "invalid approval", http.StatusBadRequest)
				return
			}
			out, e := svc.Exchange(proto.WithLeaseEpoch(req.Context(), r.LeaseEpoch), rn, r.ID, &q)
			if e != nil {
				http.Error(w, e.Error(), http.StatusConflict)
				return
			}
			if e = json.NewEncoder(w).Encode(out); e != nil {
				t.Log(e)
			}
		}, func() model.SessionPage {
			run, e := runs.Get(t.Context(), rn.TenantID, id)
			require.NoError(t, e)
			page, e := store.SessionPage(tenant.Set(t.Context(), rn.TenantID), run, service.SessionWindow, nil)
			require.NoError(t, e)
			return page
		}
}
