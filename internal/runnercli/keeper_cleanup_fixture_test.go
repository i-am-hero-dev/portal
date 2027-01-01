package runnercli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/host"
	"github.com/i-am-hero-dev/agents/keeper"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap/zaptest"

	"iamhero.dev/internal/runner/proto"
)

// deadPID is above any process id a system hands out.
const deadPID = 999999999

var keeperStarted = time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)

// leftDesk is a runner data folder with the leftovers of one session.
type leftDesk struct {
	t         *testing.T
	data, run string
	row       host.Record
	reg       *host.Registry
}

// newLeftDesk has a dead keeper whose every output line was committed; an exit is no event
// with a place in the journal.
func newLeftDesk(t *testing.T) *leftDesk {
	t.Helper()
	// Short: the sockets of the fake daemons live in it.
	data, err := os.MkdirTemp("/tmp", "k")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(data)) })
	d := &leftDesk{t: t, data: data, run: bson.NewObjectID().Hex()}
	d.reg, err = host.OpenRegistry(filepath.Join(d.data, "keeper-registry"))
	require.NoError(t, err)
	d.write("1/keeper.json", fmt.Sprintf(`{"version":%d,"keeper_pid":%d,"started":%q}`, keeper.Version, deadPID, keeperStarted.Format(time.RFC3339Nano)))
	d.write("1/exit.json", `{"code":0}`)
	d.write("1/journal.jsonl", `{"seq":1,"kind":"out","line":"x"}`+"\n"+`{"seq":2,"kind":"exit","exit":{"code":0}}`+"\n")
	d.row = host.Record{Kept: true, Spec: host.Spec{
		ID: "session-" + d.run, Options: map[string]string{"runID": d.run, "pipeline": keeperPipeline},
		Committed: &agent.Source{Keeper: fmt.Sprintf("%d-%d", deadPID, keeperStarted.UnixNano()), Seq: 1},
	}}
	d.save()
	return d
}

func (d *leftDesk) write(name, body string) {
	d.t.Helper()
	path := filepath.Join(keeperBase(d.data, d.run), name)
	require.NoError(d.t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(d.t, os.WriteFile(path, []byte(body), 0o600))
}

func (d *leftDesk) save() {
	d.t.Helper()
	require.NoError(d.t, d.reg.Save(d.row))
}

// clean runs the cleanup against a hub that answers with status and, for 200,
// says that the runs in ended are over.
func (d *leftDesk) clean(status int, ended ...string) {
	d.t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req proto.EndedRunsRequest
		if r.URL.Path != proto.PathEndedRuns || json.NewDecoder(r.Body).Decode(&req) != nil || status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		over := slices.DeleteFunc(req.Runs, func(run string) bool { return !slices.Contains(ended, run) })
		_ = json.NewEncoder(w).Encode(proto.EndedRunsReply{Ended: over}) //nolint:errcheck // the test sees what stays
	}))
	defer srv.Close()
	NewClient(srv.URL, "token").dropEndedKeepers(d.t.Context(), d.data, zaptest.NewLogger(d.t))
}

// noEndedRuns answers the cleanup's question as an older hub does.
func noEndedRuns(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != proto.PathEndedRuns {
		return false
	}
	w.WriteHeader(http.StatusNotFound)
	return true
}

// left says whether the folder and the registry row are still there.
func (d *leftDesk) left() (folder, row bool) {
	d.t.Helper()
	_, err := os.Stat(keeperBase(d.data, d.run))
	rows, problems := d.reg.Load()
	require.Empty(d.t, problems)
	return err == nil, len(rows) == 1
}

func (d *leftDesk) gone() {
	d.t.Helper()
	folder, row := d.left()
	require.False(d.t, folder, "folder")
	require.False(d.t, row, "registry row")
	require.Empty(d.t, keeperChecks(&Config{DataDir: d.data}))
}
