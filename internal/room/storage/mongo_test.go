//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/room/model"
	"iamhero.dev/internal/room/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func line(tenantID, room, text, session string, at time.Time) *model.Line {
	return &model.Line{
		ID: bson.NewObjectID(), TenantID: tenantID, Room: room, ProjectKey: "HERO", Kind: model.KindSay,
		Text: text, Author: "a", AuthorSession: session, CreatedAt: at,
	}
}

// Lines page by (createdAt, _id): lines made in the same millisecond are
// neither skipped nor repeated, rooms and tenants are separate, and the
// read position and unread count follow the same order.
func TestRoomStorage_PagingCursorsAndTenants(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_room")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	require.NoError(t, store.EnsureIndexes(context.Background()), "indexes are idempotent")

	ctx := tenant.Set(context.Background(), "t1")
	other := tenant.Set(context.Background(), "t2")
	base := utc.Now().Truncate(time.Millisecond)

	lines := make([]*model.Line, 0, 5)
	for i, txt := range []string{"1", "2", "3", "4", "5"} {
		session := ""
		if i == 1 {
			session = "s1"
		}
		at := base.Add(time.Duration(i/2) * time.Millisecond) // pairs share a millisecond
		l := line("t1", "HERO-1", txt, session, at)
		require.NoError(t, store.Insert(ctx, l))
		lines = append(lines, l)
	}
	require.NoError(t, store.Insert(ctx, line("t1", "HERO", "other room", "", base)))
	require.NoError(t, store.Insert(other, line("t2", "HERO-1", "other tenant", "", base)))

	newest, err := store.Newest(ctx, "HERO-1", 3)
	require.NoError(t, err)
	require.Len(t, newest, 3)
	assert.Equal(t, "3", newest[0].Text, "oldest first")
	assert.Equal(t, "5", newest[2].Text)

	// Page through with limit 2: every line exactly once, in order.
	var seen []string
	after := lines[0]
	seen = append(seen, "1")
	for {
		page, pErr := store.After(ctx, "HERO-1", after, 2)
		require.NoError(t, pErr)
		if len(page) == 0 {
			break
		}
		for i := range page {
			seen = append(seen, page[i].Text)
		}
		after = &page[len(page)-1]
	}
	assert.Equal(t, []string{"1", "2", "3", "4", "5"}, seen)

	found, err := store.Find(ctx, "HERO-1", lines[2].ID)
	require.NoError(t, err)
	assert.Equal(t, "3", found.Text)
	_, err = store.Find(other, "HERO-1", lines[2].ID)
	assert.Equal(t, 404, errx.HTTPStatus(err), "another tenant cannot find it")
	_, err = store.Find(ctx, "HERO", lines[2].ID)
	assert.Equal(t, 404, errx.HTTPStatus(err), "nor can another room")

	// Read position.
	_, err = store.Cursor(ctx, "s1", "HERO-1")
	assert.Equal(t, 404, errx.HTTPStatus(err))
	require.NoError(t, store.SetCursor(ctx, "s1", "HERO-1", lines[1], utc.Now()))
	require.NoError(t, store.SetCursor(ctx, "s1", "HERO-1", lines[2], utc.Now()), "a second set updates in place")
	cur, err := store.Cursor(ctx, "s1", "HERO-1")
	require.NoError(t, err)
	assert.Equal(t, lines[2].ID, cur.LineID)
	cursors, err := store.Cursors(ctx, "s1")
	require.NoError(t, err)
	assert.Len(t, cursors, 1)
	cursors, err = store.Cursors(other, "s1")
	require.NoError(t, err)
	assert.Empty(t, cursors)

	n, last, err := store.CountUnread(ctx, "HERO-1", "s1", cur)
	require.NoError(t, err)
	assert.EqualValues(t, 2, n)
	assert.True(t, last.Equal(lines[4].CreatedAt))
	n, _, err = store.CountUnread(ctx, "HERO-1", "s1", nil)
	require.NoError(t, err)
	assert.EqualValues(t, 4, n, "with no position all lines count except the session's own")

	posted, err := store.PostedRooms(ctx, "s1")
	require.NoError(t, err)
	assert.Equal(t, []string{"HERO-1"}, posted)

	// The delivered list of an owner line: a set, and tenant-scoped.
	require.NoError(t, store.MarkDelivered(ctx, "HERO-1", lines[0].ID, "s2"))
	require.NoError(t, store.MarkDelivered(ctx, "HERO-1", lines[0].ID, "s2"))
	require.NoError(t, store.MarkDelivered(other, "HERO-1", lines[0].ID, "s3"))
	got, err := store.Find(ctx, "HERO-1", lines[0].ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"s2"}, got.DeliveredTo)
}
