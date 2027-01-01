package views

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

// What asks for a person asks for the run's owner when another member reads
// it: nothing on the page lets the reader act on that run.
func TestRunState_OfAnotherMembersRun(t *testing.T) {
	hosted := model.HostedState{Seq: 1, Intervention: true}
	for name, tc := range map[string]struct {
		run  model.Run
		want string
	}{
		"running":        {model.Run{State: model.RunRunning}, "running"},
		"waiting":        {model.Run{State: model.RunWaiting}, "waits for its owner"},
		"intervention":   {model.Run{State: model.RunRunning, Hosted: hosted}, "waits for its owner"},
		"lost its agent": {model.Run{State: model.RunRunning, KeeperIssue: model.KeeperLost}, "waits for its owner"},
		"stopping":       {model.Run{State: model.RunWaiting, CancelRequested: true}, "stopping"},
		"stop stuck":     {model.Run{State: model.RunRunning, StopFailures: model.StopFailuresShown}, "waits for its owner"},
		"failed":         {model.Run{State: model.RunFailed, Hosted: hosted}, "failed"},
		"cleaned":        {model.Run{State: model.RunCleaned}, "cleaned"},
	} {
		tc.run.Others = true
		label, why := runStateParts(&tc.run)
		require.Equal(t, tc.want, label, name)
		require.Empty(t, why, name)
	}
	id := bson.NewObjectID()
	var b bytes.Buffer
	require.NoError(t, RunsFragment(RunsData{TaskID: id.Hex(), Runs: []*model.Run{{ID: id, State: model.RunRunning, Mode: model.ModeAuto, Others: true}}}).Render(context.Background(), &b))
	require.Contains(t, b.String(), "you can start yours when it ends")
}

// A run whose agent never started is failed for everybody, not only for who
// may read why.
func TestShownState_CouldNotStartIsFailedForOthersToo(t *testing.T) {
	r := &model.Run{TenantID: "team", OwnerID: "alice", State: model.RunCleaned, Reason: "could not start: no space in /home/alice"}
	theirs := r.SeenBy("bob")
	require.Equal(t, model.RunFailed, shownState(r))
	require.Equal(t, model.RunFailed, shownState(theirs))
	require.Equal(t, model.CouldNotStart, theirs.Reason)
}
