package migrations_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	authsvc "iamhero.dev/internal/auth/service"
	runnersvc "iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/internal/webhook"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

// TestSealedSecrets_RewritesLegacyValues: values written by the old Encrypt
// in all four places come out sealed for their own field and record, a
// broken value is left alone, and a second run changes nothing (HERO-268).
func TestSealedSecrets_RewritesLegacyValues(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_sealed_secrets")
	ctx := context.Background()
	require.NoError(t, ses.Connect(ctx))

	key := []byte("01234567890123456789012345678901")
	keys, err := crypto.NewKeyring("k1", key, nil)
	require.NoError(t, err)
	legacy := func(s string) string {
		v, lerr := crypto.Encrypt(s, key)
		require.NoError(t, lerr)
		return v
	}

	subID, hookID, projectID := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	insert := func(coll string, doc bson.D) {
		_, ierr := ses.Collection(coll).InsertOne(ctx, doc)
		require.NoError(t, ierr)
	}
	insert("webhook_subscriptions", bson.D{{Key: "_id", Value: subID}, {Key: "secretEnc", Value: legacy("whsec_out")}})
	insert("inbound_hooks", bson.D{{Key: "_id", Value: hookID}, {Key: "secretEnc", Value: legacy("whsec_in")}})
	insert("inbound_hooks", bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: "secretEnc", Value: "broken"}})
	insert("run_endpoints", bson.D{{Key: "tenantID", Value: "t1"}, {Key: "projectID", Value: projectID}, {Key: "keyEnc", Value: legacy("sk-model")}})
	userID := bson.NewObjectID()
	insert("users", bson.D{{Key: "_id", Value: userID}, {Key: "authProviders", Value: bson.A{
		bson.D{{Key: "type", Value: "github"}, {Key: "externalID", Value: "42"}, {Key: "accessToken", Value: legacy("gho_a")}, {Key: "refreshToken", Value: legacy("")}},
	}}})

	m := migrations.SealedSecrets(ses, keys, zap.NewNop())
	assert.Equal(t, 28, m.Version)
	require.NoError(t, m.Up(ctx))

	field := func(coll string, filter bson.D, name string) string {
		var doc bson.M
		require.NoError(t, ses.Collection(coll).FindOne(ctx, filter).Decode(&doc))
		v, _ := doc[name].(string)
		return v
	}
	open := func(v, purpose, record, want string) {
		got, oerr := keys.Open(v, purpose, record)
		require.NoError(t, oerr, purpose)
		assert.Equal(t, want, got)
	}
	out := field("webhook_subscriptions", bson.D{{Key: "_id", Value: subID}}, "secretEnc")
	open(out, webhook.PurposeWebhookSecret, subID.Hex(), "whsec_out")
	open(field("inbound_hooks", bson.D{{Key: "_id", Value: hookID}}, "secretEnc"), webhook.PurposeInboundSecret, hookID.Hex(), "whsec_in")
	open(field("run_endpoints", bson.D{{Key: "projectID", Value: projectID}}, "keyEnc"), runnersvc.PurposeEndpointKey, runnersvc.EndpointRecord("t1", projectID), "sk-model")
	assert.Equal(t, "broken", field("inbound_hooks", bson.D{{Key: "secretEnc", Value: "broken"}}, "secretEnc"), "an unreadable value is left alone")

	var u struct {
		P []struct {
			A string `bson:"accessToken"`
			R string `bson:"refreshToken"`
		} `bson:"authProviders"`
	}
	require.NoError(t, ses.Collection("users").FindOne(ctx, bson.D{{Key: "_id", Value: userID}}).Decode(&u))
	open(u.P[0].A, authsvc.PurposeOAuthAccess, authsvc.TokenRecord("github", "42"), "gho_a")
	open(u.P[0].R, authsvc.PurposeOAuthRefresh, authsvc.TokenRecord("github", "42"), "")

	// The rewritten secret is bound: it does not open as the inbound one.
	_, err = keys.Open(out, webhook.PurposeInboundSecret, subID.Hex())
	require.Error(t, err)

	require.NoError(t, m.Up(ctx))
	assert.Equal(t, out, field("webhook_subscriptions", bson.D{{Key: "_id", Value: subID}}, "secretEnc"), "a second run changes nothing")
}
