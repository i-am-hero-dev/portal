//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/page"
)

var html = []byte("<html>ok</html>")

func TestTakedown_PageSwitchedOffAnswersNotFoundAndCanComeBack(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	ctx := ctxFor("td-A")
	p, err := s.create(ctx, bson.ObjectID{}, "", "public one", html)
	require.NoError(t, err)

	_, err = s.DisablePage(context.Background(), p.Slug, "reported as phishing")
	require.NoError(t, err)
	_, err = s.BySlug(context.Background(), p.Slug)
	require.ErrorIs(t, err, page.ErrNotFound, "the pages host must not serve it")

	// The owner of the page still sees the record, marked.
	mine, err := s.Get(ctx, p.ID.Hex())
	require.NoError(t, err)
	require.NotNil(t, mine.DisabledAt)

	list, err := s.ListTakedowns(context.Background())
	require.NoError(t, err)
	var found bool
	for _, td := range list {
		if td.Scope == page.ScopePage && td.Value == p.Slug {
			found = true
			assert.Equal(t, "reported as phishing", td.Reason)
		}
	}
	assert.True(t, found)

	require.NoError(t, s.EnablePage(context.Background(), p.Slug))
	_, err = s.BySlug(context.Background(), p.Slug)
	require.NoError(t, err)
}

func TestTakedown_UnknownSlugAndLongReasonAreRefused(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	_, err := s.DisablePage(context.Background(), "not-a-slug", "")
	require.ErrorIs(t, err, page.ErrNotFound)
	_, err = s.DisablePage(context.Background(), newSlug(), "")
	require.ErrorIs(t, err, page.ErrNotFound)
	long := make([]rune, maxReason+1)
	for i := range long {
		long[i] = 'a'
	}
	_, err = s.DisablePage(context.Background(), newSlug(), string(long))
	require.Error(t, err)
	require.ErrorContains(t, err, "300")
}

func TestTakedown_AccountOffHidesPagesAndBlocksPublishing(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	a, b := ctxFor("td-acct-A"), ctxFor("td-acct-B")
	pa1, err := s.create(a, bson.ObjectID{}, "", "a1", html)
	require.NoError(t, err)
	pa2, err := s.create(a, bson.ObjectID{}, "", "a2", html)
	require.NoError(t, err)
	pb, err := s.create(b, bson.ObjectID{}, "", "b1", html)
	require.NoError(t, err)

	// One page was already switched off on its own: it must stay off later.
	_, err = s.DisablePage(context.Background(), pa2.Slug, "single")
	require.NoError(t, err)

	n, err := s.DisableAccount(context.Background(), "td-acct-A", "abuse")
	require.NoError(t, err)
	assert.EqualValues(t, 1, n, "only the page that was still on goes dark now")
	_, err = s.BySlug(context.Background(), pa1.Slug)
	require.ErrorIs(t, err, page.ErrNotFound)
	_, err = s.BySlug(context.Background(), pb.Slug)
	require.NoError(t, err, "another account is untouched")

	_, err = s.create(a, bson.ObjectID{}, "", "a3", html)
	require.ErrorIs(t, err, page.ErrAccountDisabled)
	_, err = s.create(b, bson.ObjectID{}, "", "b2", html)
	require.NoError(t, err)

	back, err := s.EnableAccount(context.Background(), "td-acct-A")
	require.NoError(t, err)
	assert.EqualValues(t, 1, back)
	_, err = s.BySlug(context.Background(), pa1.Slug)
	require.NoError(t, err)
	_, err = s.BySlug(context.Background(), pa2.Slug)
	require.ErrorIs(t, err, page.ErrNotFound, "the single switch-off stays")
	_, err = s.create(a, bson.ObjectID{}, "", "a3", html)
	require.NoError(t, err)
}
