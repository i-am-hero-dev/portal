//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/admin/storage"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// The sign-up read returns the date and record of live accounts since the
// given time: deleted and demo accounts and older ones are left out, and an
// account with no record comes back with a nil one.
func TestSignupRows_SinceAndLiveOnly(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_admin_signups")
	ctx := context.Background()
	require.NoError(t, ses.Connect(ctx))
	t.Cleanup(func() { _ = ses.Client().Disconnect(ctx) })

	now := utc.Now()
	a, b, old, gone, demo := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	insert(t, ses, "users",
		bson.D{{Key: "_id", Value: a}, {Key: "tenantID", Value: a.Hex()}, {Key: "createdAt", Value: now}, {Key: "signup", Value: bson.D{{Key: "country", Value: "UA"}, {Key: "utmSource", Value: "x"}}}},
		bson.D{{Key: "_id", Value: b}, {Key: "tenantID", Value: b.Hex()}, {Key: "createdAt", Value: now.Add(-time.Hour)}},
		bson.D{{Key: "_id", Value: old}, {Key: "tenantID", Value: old.Hex()}, {Key: "createdAt", Value: now.AddDate(0, 0, -60)}},
		bson.D{{Key: "_id", Value: gone}, {Key: "tenantID", Value: gone.Hex()}, {Key: "createdAt", Value: now}, {Key: "deletedAt", Value: now}},
		bson.D{{Key: "_id", Value: demo}, {Key: "tenantID", Value: demomode.UserID}, {Key: "createdAt", Value: now}},
	)
	rows, err := storage.New(ses).SignupRows(ctx, now.AddDate(0, 0, -29))
	require.NoError(t, err)
	require.Len(t, rows, 2)
	withRecord, without := 0, 0
	for _, r := range rows {
		if r.Signup != nil {
			withRecord++
			require.Equal(t, "UA", r.Signup.Country)
			require.Equal(t, "x", r.Signup.UTMSource)
		} else {
			without++
		}
	}
	require.Equal(t, 1, withRecord)
	require.Equal(t, 1, without)
}
