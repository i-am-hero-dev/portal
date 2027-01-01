package refresh_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/actor"
)

func ofFinding(key string) *release.SystemHold {
	return &release.SystemHold{SHA: sha("a"), Key: key, By: "security scan", Reason: "a secret\n in config.go"}
}

// holdsOnce sets a hold whose key is new, and returns it.
func holdsOnce(t *testing.T, r records, key string) model.Mark {
	t.Helper()
	s := newSite(t, r)
	s.marks.EXPECT().AddOnce(mock.Anything, mock.MatchedBy(func(m *model.Mark) bool { return m.Key == key })).
		RunAndReturn(func(_ context.Context, m *model.Mark) (*model.Mark, bool, error) {
			m.ID = bson.NewObjectID()
			return m, true, nil
		}).Once()
	m, err := s.svc.HoldOnce(alice(), project, ofFinding(key))
	require.NoError(t, err)
	assert.Equal(t, []string{"acme/app"}, s.started, "the pages and the branch")
	return *m
}

func TestHoldOnce_HoldsTheRelease(t *testing.T) {
	r, _ := twoReviewed(t)
	offers(t, r, "b")
	mark := holdsOnce(t, r, "f1")
	assert.Equal(t, []any{model.KindHold, actor.TypeSystem, "security scan", "security scan"}, []any{mark.Kind, mark.ByType, mark.ByID, mark.ByName})
	r.marks = []model.Mark{mark}
	a := offers(t, r, "")
	assert.Equal(t, release.ReasonHold, a.Blocked.Reason)
	assert.Equal(t, sha("a"), a.Blocked.Commit.SHA)
	assert.Contains(t, a.Blocked.Detail, "a secret in config.go")
}

func TestHoldOnce_AKnownKeyChangesNothing(t *testing.T) {
	r, _ := twoReviewed(t)
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	first := &model.Mark{ID: bson.NewObjectID(), Key: "f1", Reason: "first", ClearedAt: &at, ClearedByName: "Bob"}
	s := newSite(t, r)
	s.marks.EXPECT().AddOnce(mock.Anything, mock.Anything).Return(first, false, nil).Once()
	got, err := s.svc.HoldOnce(alice(), project, ofFinding("f1"))
	require.NoError(t, err)
	assert.Equal(t, first, got)
	assert.Empty(t, s.started, "no page is woken")
}

func TestHoldOnce_WhoMayClearIt(t *testing.T) {
	r, _ := twoReviewed(t)
	mark, other := holdsOnce(t, r, "f1"), holdsOnce(t, r, "f2")
	r.marks = []model.Mark{mark, other}
	s := newSite(t, r)
	s.has(mark)
	_, err := s.svc.ClearOfAgent(agent("worker"), project, mark.ID.Hex())
	require.ErrorIs(t, err, release.ErrPersonsMark)
	offers(t, r, "")
	clears(t, r, owner(), mark, "Alice", false)
	r.marks = []model.Mark{other}
	offers(t, r, "") // the other finding still holds it
	clears(t, r, owner(), other, "Alice", false)
	r.marks = nil
	offers(t, r, "b")
}

func TestHoldOnce_Refuses(t *testing.T) {
	r, _ := twoReviewed(t)
	for name, change := range map[string]func(*release.SystemHold){
		"a short sha":       func(h *release.SystemHold) { h.SHA = h.SHA[:39] },
		"no sha":            func(h *release.SystemHold) { h.SHA = "" },
		"no key":            func(h *release.SystemHold) { h.Key = "" },
		"a key too long":    func(h *release.SystemHold) { h.Key = strings.Repeat("a", 65) },
		"a key with spaces": func(h *release.SystemHold) { h.Key = "a b" },
		"nobody sets it":    func(h *release.SystemHold) { h.By = " " },
		"no reason":         func(h *release.SystemHold) { h.Reason = " \n" },
		"a reason too long": func(h *release.SystemHold) { h.Reason = strings.Repeat("ї", 301) },
	} {
		in := ofFinding("f1")
		change(in)
		_, err := newSite(t, r).svc.HoldOnce(alice(), project, in)
		require.Error(t, err, name)
	}
	in := ofFinding(strings.Repeat("a", 64))
	in.Reason = strings.Repeat("ї", 300)
	s := newSite(t, r)
	s.marks.EXPECT().AddOnce(mock.Anything, mock.Anything).Return(&model.Mark{}, false, nil).Once()
	_, err := s.svc.HoldOnce(alice(), project, in)
	require.NoError(t, err, "exactly at the limits")
}

// A rollback that does not say which one it is adds nothing beside its own hold, but the
// hold of a check is not its own: the end of that one would let the failed release ship.
func TestRolledBack_BesideTheHoldOfACheck(t *testing.T) {
	r, _ := twoReviewed(t)
	r.marks = []model.Mark{holdsOnce(t, r, "f1")}
	r.marks = append(r.marks, sends(t, r, ""))
	s := marker(t, r)
	_, held, err := s.svc.RolledBack(alice(), rollback(""))
	require.NoError(t, err)
	assert.Equal(t, 1, held, "its own hold is there now, so none is added")
}
