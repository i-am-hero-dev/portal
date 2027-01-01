package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// What the machine's owner sees about a run, another member does not: every
// text of the copy is searched, so a new field that names the machine and is
// forgotten in SeenBy fails here once it is added to this run.
func TestRun_SeenBy(t *testing.T) {
	id := bson.NewObjectID()
	r := &Run{
		TenantID: "team", OwnerID: "alice", TaskKey: "DEMO-1", State: RunFailed, Mode: ModeAuto, Step: "verify",
		RunnerID: &id, PinnedRunnerID: &id, RunnerName: "secret-mac", SessionID: "secret-session", ResumeSession: "secret-session",
		Folder: "/secret/run", Profile: "secret-login", TakeOverBy: "secret-person", TaskData: "secret-data", LeaseEpoch: 3, KeeperSession: true,
		Start:  &RunStart{Folder: "/secret/start", Prompt: "secret-prompt", On: "secret-mac"},
		Reason: "requeued: secret-mac took it but never answered", Deliveries: []Delivery{{Repo: "acme/shop", PRURL: "https://example.com/1", NeedsPR: "needs PR — clone /home/secret/shop: denied"}, {Repo: "acme/api", NeedsPR: "not delivered: kept in /home/secret/api"}},
		TemplateSecrets: []string{"secret-name"}, ApprovalLog: []ApprovalRecord{{Device: "secret-mac"}},
	}
	assert.Same(t, r, r.SeenBy("alice"))

	got := r.SeenBy("bob")
	raw, err := bson.MarshalExtJSON(got, false, false)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "secret")
	assert.NotContains(t, string(raw), id.Hex())
	assert.True(t, got.Others)
	assert.Equal(t, RunFailed, got.State)
	assert.Equal(t, "verify", got.Step)
	assert.Equal(t, OthersNeedsPR, got.Deliveries[0].NeedsPR)
	assert.Contains(t, r.Deliveries[0].NeedsPR, "denied", "the stored list is not touched")
	assert.Equal(t, OthersNotDelivered, got.Deliveries[1].NeedsPR)
	assert.Len(t, got.Deliveries, 2)
	assert.Equal(t, "secret-mac", r.RunnerName, "the stored run is not touched")

	r.RunnerName = "" // as after a requeue, which names the machine in the reason only
	assert.Empty(t, r.SeenBy("bob").Reason)

	old := &Run{TenantID: "alice"}
	assert.False(t, old.SeenBy("alice").Others, "a run from before shared tenants is its tenant's person's")
}

func TestRunner_NameForTeam(t *testing.T) {
	assert.Equal(t, "mac", (&Runner{TenantID: "alice", OwnerID: "alice", Name: "mac"}).NameForTeam())
	assert.Equal(t, "mac", (&Runner{TenantID: "alice", Name: "mac"}).NameForTeam())
	assert.NotContains(t, (&Runner{TenantID: "team", OwnerID: "alice", Name: "mac"}).NameForTeam(), "mac")
}
