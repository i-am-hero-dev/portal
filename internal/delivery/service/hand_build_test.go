package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// newBuildWorld is newHoldWorld with a build of the head that ended with conclusion.
func newBuildWorld(t *testing.T, conclusion string) *holdWorld {
	t.Helper()
	w := newHoldWorld(t)
	d, err := w.store.Find(w.ctx, w.own)
	require.NoError(t, err)
	p := d.FindPR("acme/app", 7)
	p.Checks = []model.PRCheck{{Name: "build", Conclusion: conclusion, At: utc.Now()}}
	p.Gate = &model.MergeGate{SHA: "a1", Build: "build"}
	require.NoError(t, w.store.Save(w.ctx, d))
	return w
}

func (w *holdWorld) ask(sha string) error {
	return w.svc.AskBuild(w.ctx, w.proj, "acme/app", 7, sha)
}

func (w *holdWorld) builds(t *testing.T) []model.HandBuild {
	t.Helper()
	d, err := w.store.Find(w.ctx, w.own)
	require.NoError(t, err)
	return d.Builds
}

func TestService_AskBuild(t *testing.T) {
	w := newBuildWorld(t, "failure")
	pub := &recPublisher{}
	w.svc.cfg.Publisher = pub

	require.NoError(t, w.ask("a1"))

	require.Len(t, w.builds(t), 1)
	assert.Equal(t, model.BuildAsked, w.builds(t)[0].State)
	assert.Equal(t, "agent#1", w.builds(t)[0].ByID)
	assert.Empty(t, w.auto.got, "the request waits for no Temporal: the event wakes the auto-merge")
	require.Len(t, pub.got, 1)
	assert.Contains(t, string(pub.got[0].Data), delivery.BuildAskedKey)
}

func TestBuild_TwoPressesAtOnce(t *testing.T) {
	w := newBuildWorld(t, "failure")
	st := &racingStore{memStore: w.store}
	st.between = func() { require.NoError(t, w.ask("a1")) }
	w.svc.cfg.Storage = st

	err := w.ask("a1")

	var e *errx.Error
	require.ErrorAs(t, err, &e)
	assert.Contains(t, err.Error(), "has not started yet")
	assert.Len(t, w.builds(t), 1)
}

func TestService_AskBuild_Refused(t *testing.T) {
	for name, tc := range map[string]struct{ conclusion, sha, why string }{
		"moved head": {"failure", "a0", "another commit"},
		"green":      {"success", "a1", "did not end red"},
	} {
		w := newBuildWorld(t, tc.conclusion)

		err := w.ask(tc.sha)

		require.Error(t, err, name)
		assert.Contains(t, err.Error(), tc.why, name)
		assert.Empty(t, w.builds(t), name)
	}
}
