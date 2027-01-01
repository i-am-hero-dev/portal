//go:build integration

package storage_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

type heldFixture struct {
	*attachment.Service
	blobs   *storedObjects
	jobs    *startedJobs
	expires []attachment.DirectInput
}

func newHeld(t *testing.T) *heldFixture {
	t.Helper()
	store, objects := newDirectStore(t)
	mockJobs, jobs := newDirectJobs(t)
	f := &heldFixture{blobs: objects, jobs: jobs}
	f.Service = newSvc(t).WithBlobs(store).WithDirectUploads(mockJobs).WithHeldExpiry(func(_ context.Context, in attachment.DirectInput) error {
		f.expires = append(f.expires, in)
		return nil
	})
	return f
}

// send uploads a held file and lets the waiter check it.
func (f *heldFixture) send(t *testing.T, ctx context.Context, name string, data []byte) string {
	t.Helper()
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error { c.SetContext(ctx); return c.Next() })
	attachment.NewHandler(f.Service, nil, nil).RegisterRoutes(app)
	out := directCall(t, app, f.blobs, http.MethodPost, attachment.HeldUploadURL, fmt.Sprintf(`{"name":%q,"size":%d}`, name, len(data)), http.StatusOK)
	token, ok := out["token"].(string)
	require.True(t, ok)
	f.blobs.data[f.blobs.key] = data
	require.NoError(t, verifyDirect(t, f.Service, f.jobs.in))
	return token
}

func TestHeld_IsTakenOnceByItsTenant(t *testing.T) {
	f, ctx, taskID := newHeld(t), ctxFor("held-take"), bson.NewObjectID()
	shot := pngBytes(t)
	token := f.send(t, ctx, "shot.png", shot)
	require.Len(t, f.expires, 1)

	st, err := f.DirectStatus(ctx, token, false)
	require.NoError(t, err)
	require.Equal(t, "ready", st.State)
	held, err := f.Held(ctx, token)
	require.NoError(t, err)
	require.Equal(t, len(shot), held.Size)
	require.Empty(t, held.Data)

	_, err = f.Held(ctxFor("held-other"), token)
	require.ErrorIs(t, err, attachment.ErrHeldGone)
	_, err = f.Take(ctxFor("held-other"), token, taskID)
	require.ErrorIs(t, err, attachment.ErrHeldGone)

	puts := f.blobs.puts
	a, err := f.Take(ctx, token, taskID)
	require.NoError(t, err)
	require.True(t, bytes.Equal(shot, a.Data), "the bytes come from the database")
	require.Equal(t, puts, f.blobs.puts)
	list, err := f.List(ctx, taskID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	stored, err := f.Get(ctx, a.ID.Hex())
	require.NoError(t, err)
	require.Empty(t, stored.Data, "the database keeps no copy of a taken file")
	require.False(t, stored.Held)

	_, err = f.Take(ctx, token, bson.NewObjectID())
	require.ErrorIs(t, err, attachment.ErrHeldGone)
	require.NoError(t, dropHeld(t, f.Service, f.expires[0]))
	list, err = f.List(ctx, taskID)
	require.NoError(t, err)
	require.Len(t, list, 1, "the expiry leaves a taken file")
}

func TestHeld_UntakenFileIsRemoved(t *testing.T) {
	f, ctx := newHeld(t), ctxFor("held-drop")
	token := f.send(t, ctx, "note.txt", []byte("milk"))
	a, err := f.Held(ctx, token)
	require.NoError(t, err)
	require.Contains(t, f.blobs.data, a.Key)
	f.WithObjectDeletion(func(context.Context, string) error { return errors.New("no connection") })
	require.Error(t, dropHeld(t, f.Service, f.expires[0]))
	_, err = f.Take(ctx, token, bson.NewObjectID())
	require.ErrorIs(t, err, attachment.ErrHeldGone, "nobody takes a file that is going")
	f.WithObjectDeletion(nil)
	require.NoError(t, dropHeld(t, f.Service, f.expires[0]), "the next run finishes")
	require.NoError(t, dropHeld(t, f.Service, f.expires[0]), "safe to repeat")
	_, err = f.Get(ctx, a.ID.Hex())
	require.ErrorIs(t, err, attachment.ErrNotFound)
	require.NotContains(t, f.blobs.data, a.Key)
	_, err = f.Take(ctx, token, bson.NewObjectID())
	require.ErrorIs(t, err, attachment.ErrHeldGone)
}

func TestHeld_TokenOutlivesTheUploadAndEndsBeforeTheFile(t *testing.T) {
	f, ctx := newHeld(t), ctxFor("held-time")
	token := f.send(t, ctx, "note.txt", []byte("milk"))
	require.NotEmpty(t, token)
	var l struct {
		ExpiresAt time.Time `bson:"expiresAt"`
	}
	links := testSession(t).Collection("attachmentUploadLinks")
	require.NoError(t, links.FindOne(ctx, bson.D{{Key: "tenantID", Value: "held-time"}, {Key: "held", Value: true}}).Decode(&l))
	require.Greater(t, l.ExpiresAt.Sub(utc.Now()), 25*time.Minute)
	require.Less(t, l.ExpiresAt.Sub(utc.Now()), attachment.HeldDrop)
}

func TestHeld_RefusedAndPlainUploadsCannotBeTaken(t *testing.T) {
	f, ctx := newHeld(t), ctxFor("held-refused")
	bad := f.send(t, ctx, "drawing.svg", []byte("<svg/>"))
	st, err := f.DirectStatus(ctx, bad, false)
	require.NoError(t, err)
	require.Equal(t, "failed", st.State)
	require.Contains(t, st.Error, "attach images")
	plain, _, err := f.NewUploadLink(ctx, bson.NewObjectID())
	require.NoError(t, err)
	for _, token := range []string{bad, plain, "", "unknown"} {
		_, err = f.Take(ctx, token, bson.NewObjectID())
		require.ErrorIs(t, err, attachment.ErrHeldGone)
	}
}

func TestHeld_OverHTTP(t *testing.T) {
	f, ctx := newHeld(t), ctxFor("held-http")
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).JSON(fiber.Map{})
	}})
	app.Use(func(c fiber.Ctx) error { c.SetContext(ctx); return c.Next() })
	attachment.NewHandler(f.Service, func(_ context.Context, id string) (bson.ObjectID, error) {
		if id == bson.NilObjectID.Hex() {
			return bson.NilObjectID, errx.NotFound("task not found")
		}
		return bson.NilObjectID, nil
	}, nil).RegisterRoutes(app)

	out := directCall(t, app, f.blobs, http.MethodPost, attachment.HeldUploadURL, `{"name":"note.txt","size":4}`, http.StatusOK)
	require.NotEmpty(t, out["token"])
	directCall(t, app, f.blobs, http.MethodPost, attachment.HeldUploadURL, `{"name":"note.txt","size":6000000}`, http.StatusUnprocessableEntity)
	onTask := directCall(t, app, f.blobs, http.MethodPost, "/tasks/"+bson.NewObjectID().Hex()+"/attachments/direct", `{"name":"note.txt","size":4}`, http.StatusOK)
	require.NotContains(t, onTask, "token")

	a, err := f.Held(ctx, f.send(t, ctx, "note.txt", []byte("milk")))
	require.NoError(t, err)
	directCall(t, app, f.blobs, http.MethodGet, "/attachments/"+a.ID.Hex(), "", http.StatusNotFound)
	directCall(t, app, f.blobs, http.MethodDelete, "/attachments/"+a.ID.Hex(), "", http.StatusNotFound)
}
