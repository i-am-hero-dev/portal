package migrations

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/pkg/mg"
)

// rewriteAreaLists spells the "areas" list of every document of the tenant
// (api tokens, oauth codes) with the canonical names, dropping names that
// became equal. Names without a matching project area stay as they are.
func rewriteAreaLists(ctx context.Context, coll *mongo.Collection, tenantID string, canon map[string]string) error {
	cur, err := coll.Find(ctx, bson.D{{Key: "tenantID", Value: tenantID}})
	if err != nil {
		return fmt.Errorf("find documents with areas: %w", err)
	}
	defer cur.Close(ctx) //nolint:errcheck // read cursor at the end of a one-off migration
	for cur.Next(ctx) {
		var d struct {
			ID    bson.ObjectID `bson:"_id"`
			Areas []string      `bson:"areas"`
		}
		if err := cur.Decode(&d); err != nil {
			return fmt.Errorf("decode document: %w", err)
		}
		next := make([]string, 0, len(d.Areas))
		for _, a := range d.Areas {
			if c, ok := canon[strings.ToLower(strings.TrimSpace(a))]; ok {
				a = c
			}
			if !slices.Contains(next, a) {
				next = append(next, a)
			}
		}
		if slices.Equal(next, d.Areas) {
			continue
		}
		if _, err := coll.UpdateOne(ctx, bson.D{{Key: "_id", Value: d.ID}}, bson.D{{Key: "$set", Value: bson.D{{Key: "areas", Value: next}}}}); err != nil {
			return fmt.Errorf("rewrite areas of %s: %w", d.ID.Hex(), err)
		}
	}
	return cur.Err()
}

// rewriteFocus spells the profile focus of the tenant's users with the
// canonical name.
func rewriteFocus(ctx context.Context, session *mg.Session, tenantID string, canon map[string]string) error {
	users := session.Collection("users")
	cur, err := users.Find(ctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: "preferences.focusArea", Value: bson.D{{Key: "$nin", Value: bson.A{"", nil}}}}})
	if err != nil {
		return fmt.Errorf("find users with a focus: %w", err)
	}
	defer cur.Close(ctx) //nolint:errcheck // read cursor at the end of a one-off migration
	for cur.Next(ctx) {
		var u struct {
			ID          bson.ObjectID `bson:"_id"`
			Preferences struct {
				FocusArea string `bson:"focusArea"`
			} `bson:"preferences"`
		}
		if err := cur.Decode(&u); err != nil {
			return fmt.Errorf("decode user: %w", err)
		}
		c, ok := canon[strings.ToLower(strings.TrimSpace(u.Preferences.FocusArea))]
		if !ok || c == u.Preferences.FocusArea {
			continue
		}
		if _, err := users.UpdateOne(ctx, bson.D{{Key: "_id", Value: u.ID}}, bson.D{{Key: "$set", Value: bson.D{{Key: "preferences.focusArea", Value: c}}}}); err != nil {
			return fmt.Errorf("rewrite focus of %s: %w", u.ID.Hex(), err)
		}
	}
	return cur.Err()
}
