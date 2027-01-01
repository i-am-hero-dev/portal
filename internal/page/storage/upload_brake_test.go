//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/objectjob"
	"iamhero.dev/internal/page"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

func TestCreate_UploadBrakePerAccount(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	lim, _ := newLimiter(t, 2)
	s.WithLimiter(lim)
	a, b := ctxFor("brake-A"), ctxFor("brake-B")
	for i := 0; i < 2; i++ {
		_, err := s.create(a, bson.ObjectID{}, "", "p", html)
		require.NoError(t, err)
	}
	_, err := s.create(a, bson.ObjectID{}, "", "p", html)
	var e *errx.Error
	require.ErrorAs(t, err, &e)
	assert.Equal(t, errx.KindRateLimited, e.Kind())
	assert.Contains(t, err.Error(), "an hour")
	assert.Contains(t, err.Error(), "8 minutes")
	_, err = s.create(b, bson.ObjectID{}, "", "p", html)
	require.NoError(t, err, "another account has its own count")
}

// The brake is the person's: a second tenant gives no new uploads, and a member's
// uploads take none from another member. An upload link counts for its maker.
func TestCreate_UploadBrakeIsThePersons(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	lim, _ := newLimiter(t, 2)
	s.WithLimiter(lim)
	own := actor.WithOwner(ctxFor("brake-alice"), "brake-alice")
	shared := actor.WithOwner(ctxFor("brake-shared"), "brake-alice")
	bob := actor.WithOwner(ctxFor("brake-shared"), "brake-bob")
	_, err := s.create(own, bson.ObjectID{}, "", "p", html)
	require.NoError(t, err)

	upload := func(ctx context.Context) error {
		token, _, lerr := s.NewUploadLink(ctx, bson.ObjectID{}, "", "p")
		require.NoError(t, lerr)
		_, lerr = s.CreateWithLink(context.Background(), token, "p.html", html)
		return lerr
	}
	require.NoError(t, upload(shared))
	var e *errx.Error
	require.ErrorAs(t, upload(shared), &e, "one page in each tenant used up the two")
	assert.Equal(t, errx.KindRateLimited, e.Kind())
	require.NoError(t, upload(bob))
}

// Whoever opens a link, signed in or not, the count is its maker's: with one
// request (create) and with the direct upload (reserve).
func TestUploadLink_BrakeIsTheMakersWhoeverUploads(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	store, _ := newStageStore(t)
	s.use(page.NewR2Blobs(store))
	lim, seen := newLimiter(t, 9)
	s.WithLimiter(lim)
	s.WithDirectUploads(newStagedJobs(t, &objectjob.StagedInput{}))
	alice := actor.WithOwner(ctxFor("link-shared"), "link-alice")
	bobsBrowser := actor.WithPerson(ctxFor("link-bob"), "link-bob")

	token, _, err := s.NewUploadLink(alice, bson.ObjectID{}, "", "p")
	require.NoError(t, err)
	p, err := s.CreateWithLink(bobsBrowser, token, "p.html", html)
	require.NoError(t, err)
	assert.Equal(t, "link-shared", p.TenantID)
	assert.Equal(t, map[string]int{"pages:link-alice": 1}, seen)

	token, _, err = s.NewUploadLink(alice, bson.ObjectID{}, "", "p")
	require.NoError(t, err)
	app := errorApp()
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(bobsBrowser)
		return c.Next()
	})
	page.NewHandler(s.Service, nil, testPagesOrigin).RegisterPublicRoutes(app)
	st, _ := call(t, app, http.MethodPost, "/page-uploads/"+token+"/prepare", fmt.Sprintf(`{"name":"p.html","size":%d}`, len(html)))
	require.Equal(t, http.StatusOK, st)
	assert.Equal(t, map[string]int{"pages:link-alice": 2}, seen)

	// A link without a maker is its tenant's.
	token, _, err = s.NewUploadLink(ctxFor("link-old"), bson.ObjectID{}, "", "p")
	require.NoError(t, err)
	_, err = s.links().UpdateOne(context.Background(), bson.D{{Key: "hash", Value: hashToken(token)}},
		bson.D{{Key: "$unset", Value: bson.D{{Key: "ownerID", Value: ""}}}})
	require.NoError(t, err)
	// The request has an owner of its own: without the fallback the count would be theirs.
	_, err = s.CreateWithLink(actor.WithOwner(ctxFor("link-bob"), "link-bob"), token, "p.html", html)
	require.NoError(t, err)
	assert.Equal(t, 1, seen["pages:link-old"])
}
