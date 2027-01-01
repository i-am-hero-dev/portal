package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.uber.org/zap"

	authsvc "iamhero.dev/internal/auth/service"
	runnersvc "iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/seed"
	"iamhero.dev/internal/webhook"
	"iamhero.dev/pkg/crypto"
	"iamhero.dev/pkg/mg"
)

// SealedSecrets rewrites every stored secret into the keyring format
// (HERO-268): "v1:<key id>:…" sealed for its field and record. Before it,
// values were bare AES-GCM with no key id and no binding, which the hub no
// longer opens. Covered: webhook and inbound-hook signing secrets, project
// model-endpoint keys, OAuth provider tokens.
//
// Idempotent: a value already under the current key is left as it is, so a
// re-run (or the same rewrite registered again after a key rotation) only
// touches what still needs it. A value that does not decrypt with any known
// key was already unusable; it is logged and skipped rather than blocking
// the deploy. A nil keyring (dev without a valid ENCRYPTION_KEY) skips it.
func SealedSecrets(session *mg.Session, keys *crypto.Keyring, log *zap.Logger) seed.Migration {
	return seed.Migration{
		Version:     28,
		Description: "rewrite stored secrets with key id and field/record binding (HERO-268)",
		Up: func(ctx context.Context) error {
			if keys == nil {
				// Only a dev setup gets here: production does not start
				// without a valid key (config.Validate).
				log.Warn("no valid ENCRYPTION_KEY: stored secrets not rewritten")
				return nil
			}
			r := rewriter{keys: keys, log: log}
			if err := r.field(ctx, session.Collection("webhook_subscriptions"), "secretEnc", webhook.PurposeWebhookSecret, idRecord); err != nil {
				return err
			}
			if err := r.field(ctx, session.Collection("inbound_hooks"), "secretEnc", webhook.PurposeInboundSecret, idRecord); err != nil {
				return err
			}
			if err := r.field(ctx, session.Collection("run_endpoints"), "keyEnc", runnersvc.PurposeEndpointKey, endpointRecord); err != nil {
				return err
			}
			if err := r.users(ctx, session.Collection("users")); err != nil {
				return err
			}
			log.Info("sealed secrets", zap.Int("rewritten", r.rewritten), zap.Int("skipped", r.skipped))
			return nil
		},
	}
}

// rewriter counts what it did, for the one summary line.
type rewriter struct {
	keys      *crypto.Keyring
	log       *zap.Logger
	rewritten int
	skipped   int
}

// idRecord: the record of a webhook or inbound hook is its _id.
func idRecord(doc bson.M) string {
	id, _ := doc["_id"].(bson.ObjectID)
	return id.Hex()
}

// endpointRecord: an endpoint is one per tenant, project and owner.
func endpointRecord(doc bson.M) string {
	tenant, _ := doc["tenantID"].(string)
	project, _ := doc["projectID"].(bson.ObjectID)
	owner, _ := doc["ownerID"].(string)
	return runnersvc.EndpointRecord(tenant, owner, project)
}

// field rewrites one string field of every document of coll.
func (r *rewriter) field(ctx context.Context, coll *mongo.Collection, name, purpose string, record func(bson.M) string) error {
	cur, err := coll.Find(ctx, bson.D{{Key: name, Value: bson.D{{Key: "$type", Value: "string"}, {Key: "$ne", Value: ""}}}})
	if err != nil {
		return fmt.Errorf("list %s: %w", coll.Name(), err)
	}
	defer cur.Close(ctx) //nolint:errcheck // read cursor of a one-off migration
	for cur.Next(ctx) {
		var doc bson.M
		if err := cur.Decode(&doc); err != nil {
			return fmt.Errorf("decode %s: %w", coll.Name(), err)
		}
		old, _ := doc[name].(string)
		next, ok := r.one(old, purpose, record(doc), coll.Name())
		if !ok {
			continue
		}
		// Filter on the old value too: a value changed meanwhile is not overwritten.
		if _, err := coll.UpdateOne(ctx,
			bson.D{{Key: "_id", Value: doc["_id"]}, {Key: name, Value: old}},
			bson.D{{Key: "$set", Value: bson.D{{Key: name, Value: next}}}},
		); err != nil {
			return fmt.Errorf("update %s: %w", coll.Name(), err)
		}
	}
	return cur.Err()
}

// users rewrites the access and refresh token of every provider link.
func (r *rewriter) users(ctx context.Context, coll *mongo.Collection) error {
	cur, err := coll.Find(ctx, bson.D{{Key: "authProviders.0", Value: bson.D{{Key: "$type", Value: "object"}}}})
	if err != nil {
		return fmt.Errorf("list users: %w", err)
	}
	defer cur.Close(ctx) //nolint:errcheck // read cursor of a one-off migration
	for cur.Next(ctx) {
		var u struct {
			ID        bson.ObjectID `bson:"_id"`
			Providers []struct {
				Type         string `bson:"type"`
				ExternalID   string `bson:"externalID"`
				AccessToken  string `bson:"accessToken"`
				RefreshToken string `bson:"refreshToken"`
			} `bson:"authProviders"`
		}
		if err := cur.Decode(&u); err != nil {
			return fmt.Errorf("decode user: %w", err)
		}
		set := bson.D{}
		filter := bson.D{{Key: "_id", Value: u.ID}}
		for i, p := range u.Providers {
			rec := authsvc.TokenRecord(p.Type, p.ExternalID)
			for _, f := range []struct{ name, val, purpose string }{
				{"accessToken", p.AccessToken, authsvc.PurposeOAuthAccess},
				{"refreshToken", p.RefreshToken, authsvc.PurposeOAuthRefresh},
			} {
				if next, ok := r.one(f.val, f.purpose, rec, "users"); ok {
					path := fmt.Sprintf("authProviders.%d.%s", i, f.name)
					set = append(set, bson.E{Key: path, Value: next})
					filter = append(filter, bson.E{Key: path, Value: f.val})
				}
			}
		}
		if len(set) == 0 {
			continue
		}
		if _, err := coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: set}}); err != nil {
			return fmt.Errorf("update user tokens: %w", err)
		}
	}
	return cur.Err()
}

// one returns the rewritten value and true when it must be written.
func (r *rewriter) one(old, purpose, record, where string) (string, bool) {
	if !r.keys.NeedsRewrite(old) {
		return "", false
	}
	next, err := r.keys.Rewrite(old, purpose, record)
	if err != nil {
		r.skipped++
		r.log.Warn("secret does not decrypt, left as it is", zap.String("collection", where), zap.String("purpose", purpose), zap.Error(err))
		return "", false
	}
	r.rewritten++
	return next, true
}
