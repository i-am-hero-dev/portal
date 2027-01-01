package handlers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/proto"
)

// The grant carries the lease of the request that asked for it: the check of an
// upload, which has no lease header, cannot borrow a newer one.
func TestLeaseEpoch_DirectUploadWaiter(t *testing.T) {
	ctx := context.Background()
	e, tasks, desk := directEnv(t)
	token := e.pairAs(t, "alice")
	task := tasks.add("DEMO-3")
	queueAuto(t, task)
	req := jsonReq(proto.PathLease, "{}", token)
	req.Header.Set(proto.LeaseHeader, "0")
	code, body := e.do(t, req)
	require.Equal(t, http.StatusOK, code, body)
	var grant proto.Run
	require.NoError(t, json.Unmarshal([]byte(body), &grant))
	require.EqualValues(t, 1, grant.LeaseEpoch)
	id, err := bson.ObjectIDFromHex(grant.ID)
	require.NoError(t, err)
	for _, tc := range []struct {
		route, name, data string
		stale             bool
	}{
		{"files", "note.txt", "result", false},
		{"shots", "today-390-dark.png", "\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 16), false},
		{"files", "late.txt", "late", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := jsonReq(fmt.Sprintf("/api/runner/v1/runs/%s/%s/prepare", grant.ID, tc.route), fmt.Sprintf(`{"name":%q,"size":%d}`, tc.name, len(tc.data)), token)
			request.Header.Set(proto.LeaseHeader, "1")
			status, reply := e.do(t, request)
			require.Equal(t, http.StatusOK, status, reply)
			var prep attachment.RunPreparation
			require.NoError(t, json.Unmarshal([]byte(reply), &prep))
			if tc.stale {
				require.NoError(t, lastRuns.Set(ctx, "alice", id, bson.D{{Key: "leaseEpoch", Value: 2}}))
			}
			n := len(desk.uploads) - 1
			require.Equal(t, strconv.Itoa(n), strings.TrimSuffix(strings.TrimPrefix(prep.StatusURL, "/uploads/"), "/status"))
			run, err := lastRuns.Get(ctx, "alice", id)
			require.NoError(t, err)
			grant := attachment.RunUpload{LeaseEpoch: 1, RunID: id, RunnerID: *run.RunnerID, Shot: tc.route == "shots"}
			require.Equal(t, upload{"alice", task.ID, grant, tc.name, len(tc.data)}, desk.uploads[n])
			desk.store.objs[strconv.Itoa(n)] = []byte(tc.data)
			if tc.stale {
				require.ErrorIs(t, desk.verify(n), runner.ErrStaleEpoch)
				return
			}
			require.NoError(t, desk.verify(n))
		})
	}
	require.Equal(t, 2, desk.pushes)
	stored, err := lastRuns.Get(ctx, "alice", id)
	require.NoError(t, err)
	require.Equal(t, []string{"note.txt"}, stored.Files)
	require.Equal(t, []string{"browser-today-390-dark.png"}, stored.Shots)
}
