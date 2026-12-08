package views

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

// A take-over that could not start (no session) does not hide Take over of
// the agent run; one that ran does (HERO-224 prod check).
func TestTakeOverable_SkipsAHandsOnRunThatNeverStarted(t *testing.T) {
	m := bson.NewObjectID()
	auto := &model.Run{Mode: model.ModeAuto, State: model.RunCleaned, SessionID: "s", Repos: []string{"a/b"}, RunnerID: &m}
	failed := &model.Run{Mode: model.ModeHandsOn, State: model.RunCleaned, TakeOver: true}
	ran := &model.Run{Mode: model.ModeHandsOn, State: model.RunCleaned, TakeOver: true, SessionID: "s"}

	require.Same(t, auto, (&RunsData{Runs: []*model.Run{failed, auto}}).TakeOverable())
	require.Nil(t, (&RunsData{Runs: []*model.Run{ran, failed, auto}}).TakeOverable())
}

func TestShownState_ARunThatNeverStartedReadsFailed(t *testing.T) {
	require.Equal(t, model.RunFailed, shownState(&model.Run{State: model.RunCleaned, Reason: "could not start: herdr could not open a space"}))
	require.Equal(t, model.RunCleaned, shownState(&model.Run{State: model.RunCleaned, Reason: "stopped by the owner"}))
}

// HERO-285 review: a run that ended non-zero (verify stopped improving)
// reads "failed", not a green "cleaned".
func TestShownState_NonZeroExitIsFailed(t *testing.T) {
	one, zero := 1, 0
	require.Equal(t, model.RunFailed, shownState(&model.Run{State: model.RunCleaned, ExitCode: &one, Reason: "verify stopped improving: errors 2 → 1 → 1 → 1"}))
	require.Equal(t, model.RunCleaned, shownState(&model.Run{State: model.RunCleaned, ExitCode: &zero}))
	require.Equal(t, model.RunCleaned, shownState(&model.Run{State: model.RunCleaned}))
}
