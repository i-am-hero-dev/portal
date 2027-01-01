//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/faults"
)

// B is released between the look at the claims and the writes of C's release:
// B's own release found nothing to end.
func TestRelease_OfWhatIsBeingReopened(t *testing.T) {
	r := newReleaseRig(t)
	r.claim(0, "A")
	r.claim(60, "B")
	r.claim(120, "C")
	r.afterClaims = func() { r.release(180, "B", byTool, byHook) }
	r.release(180, "C", byTool)
	r.works("A")
	assert.Equal(t, []string{"A"}, r.covers(190))
}

func withFaults(t *testing.T) (*releaseRig, *faults.Mongo) {
	t.Helper()
	ses := dockermongo.PackageDatabase(t)
	db := faults.NewMongo(t, dockermongo.SharedURI(t), ses.Collection("x").Database().Name())
	return newReleaseRigOn(t, db.Session()), db
}

// Neither the row nor the interval is changed: the next event does both.
func TestRelease_TheFirstWriteFails(t *testing.T) {
	r, db := withFaults(t)
	r.claim(0, "A")
	r.claim(60, "B")
	r.tasks["B"].Claim = nil
	db.Fail("agent_sessions", 1)
	require.ErrorIs(t, r.svc.EndTask(r.ctx, "s1", model.Binding{TaskID: r.tasks["B"].ID, TaskKey: "B"}, r.at(120)), faults.ErrInjected)
	r.works("B")
	r.hook(130, "PostToolUse", "Bash", "")
	r.works("A")
}

// A claim that ran out is no release: the session may still be on the task.
func TestInterval_AnExpiredClaimStaysOpen(t *testing.T) {
	r := newReleaseRig(t)
	r.claim(0, "A")
	r.claim(60, "B")
	r.tasks["B"].Claim.ExpiresAt = base
	r.hook(130, "PostToolUse", "Bash", "")
	r.works("B")
}

// A key that may not see the task cannot tell that it was released.
func TestInterval_ATaskOutsideTheKeyStaysOpen(t *testing.T) {
	r := newReleaseRig(t)
	r.claim(0, "B")
	delete(r.tasks, "B")
	r.hook(130, "PostToolUse", "Bash", "")
	r.works("B")
}

// The row is moved, the interval is not: the next event finishes it.
func TestRelease_TheSecondWriteFails(t *testing.T) {
	for name, tc := range map[string]struct {
		keys []string
		want string
	}{"another is held": {[]string{"A", "B"}, "A"}, "none is held": {[]string{"B"}, ""}} {
		t.Run(name, func(t *testing.T) {
			r, db := withFaults(t)
			for i, key := range tc.keys {
				r.claim(float64(60*i), key)
			}
			r.tasks["B"].Claim = nil
			db.Fail("agent_session_tasks", 1)
			byHook(r, 120, "B")
			bound, open := r.open()
			require.Equal(t, tc.want, bound)
			require.Equal(t, []string{"B"}, open)
			r.hook(130, "PostToolUse", "Bash", "")
			r.works(tc.want)
		})
	}
}

// The end of B is stored and its answer is lost: A is opened by the next event.
func TestRelease_TheAnswerIsLost(t *testing.T) {
	r, db := withFaults(t)
	r.claim(0, "A")
	r.claim(60, "B")
	r.tasks["B"].Claim = nil
	db.LoseAnswer("agent_session_tasks", 1)
	byHook(r, 120, "B")
	r.hook(130, "PostToolUse", "Bash", "")
	r.works("A")
}

// The hook of the claim arrives after both notices of the release.
func TestClaim_ItsEventComesAfterTheRelease(t *testing.T) {
	r := newReleaseRig(t)
	r.claim(0, "A")
	r.lease("B", "tok#s1", 60)
	b := model.Binding{ID: bson.NewObjectID(), TaskID: r.tasks["B"].ID, TaskKey: "B"}
	require.NoError(t, r.store.BindInterval(r.ctx, "s1", b, r.at(60)))
	r.release(61, "B", byTool, byHook)
	r.works("A")
	r.hook(63, "PostToolUse", model.ToolClaimTask, "B")
	r.works("A")
}

// It is released right after the event found it claimed.
func TestClaim_ReleasedWhileItsEventIsStored(t *testing.T) {
	r := newReleaseRig(t)
	r.claim(0, "A")
	r.lease("B", "tok#s1", 60)
	r.afterClaims = func() { r.tasks["B"].Claim = nil }
	r.hook(60, "PostToolUse", model.ToolClaimTask, "B")
	r.hook(61, "PostToolUse", "Bash", "")
	r.release(62, "B", byTool)
	r.works("A")
}

func TestRelease_ARefusedOneChangesNothing(t *testing.T) {
	r := newReleaseRig(t)
	r.claim(0, "A")
	r.claim(60, "B")
	r.hook(120, "PostToolUseFailure", model.ToolReleaseTask, "B")
	r.works("B")
}
