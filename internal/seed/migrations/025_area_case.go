package migrations

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

// AreaCase merges area names that differ only in case ("Softhobby" and
// "SOFTHOBBY" on one tenant) into one spelling. Areas are the free-text
// project.area field, and agents typed them differently, so the sidebar
// showed two groups and a focus on one hid the other.
//
// Per tenant: group the project areas by lowercase; the canonical spelling
// is the most used one (ties: the one whose project was created first).
// Every variant is renamed to it, and the places that remember an area by
// name follow: api_tokens.areas, oauthCodes.areas and the profile focus
// (users.preferences.focusArea). Names that do not match any project area
// (a token limited to an area with no projects yet) are left as they are.
//
// Idempotent: once a tenant has a single spelling nothing differs, so a
// second run writes nothing.
func AreaCase(session *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     25,
		Description: "merge project areas that differ only in case; rewrite token, oauth code and focus areas",
		Database:    "mongodb",
		Up: func(ctx context.Context) error {
			byTenant, err := areaVariants(ctx, session)
			if err != nil {
				return err
			}
			for tenantID, groups := range byTenant {
				canon := map[string]string{} // lowercase -> canonical spelling
				for lower, variants := range groups {
					canon[lower] = pickCanonical(variants)
				}
				if err := renameProjectAreas(ctx, session, tenantID, groups, canon); err != nil {
					return err
				}
				if err := rewriteAreaLists(ctx, session.Collection("api_tokens"), tenantID, canon); err != nil {
					return fmt.Errorf("api_tokens of %s: %w", tenantID, err)
				}
				if err := rewriteAreaLists(ctx, session.Collection("oauthCodes"), tenantID, canon); err != nil {
					return fmt.Errorf("oauthCodes of %s: %w", tenantID, err)
				}
				if err := rewriteFocus(ctx, session, tenantID, canon); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

// areaVariant is one spelling of an area on one tenant.
type areaVariant struct {
	name    string
	used    int       // live (not deleted) projects with this spelling
	created time.Time // creation time of the oldest project with it
}

// areaVariants reads every project area, grouped tenant -> lowercase ->
// spellings.
func areaVariants(ctx context.Context, session *mg.Session) (map[string]map[string][]*areaVariant, error) {
	cur, err := session.Collection("projects").Find(ctx, bson.D{{Key: "area", Value: bson.D{{Key: "$nin", Value: bson.A{"", nil}}}}})
	if err != nil {
		return nil, fmt.Errorf("find projects with an area: %w", err)
	}
	defer cur.Close(ctx) //nolint:errcheck // read cursor at the end of a one-off migration
	out := map[string]map[string][]*areaVariant{}
	for cur.Next(ctx) {
		var p struct {
			TenantID  string     `bson:"tenantID"`
			Area      string     `bson:"area"`
			CreatedAt time.Time  `bson:"createdAt"`
			DeletedAt *time.Time `bson:"deletedAt"`
		}
		if err := cur.Decode(&p); err != nil {
			return nil, fmt.Errorf("decode project: %w", err)
		}
		if out[p.TenantID] == nil {
			out[p.TenantID] = map[string][]*areaVariant{}
		}
		lower := strings.ToLower(strings.TrimSpace(p.Area))
		var v *areaVariant
		for _, c := range out[p.TenantID][lower] {
			if c.name == p.Area {
				v = c
			}
		}
		if v == nil {
			v = &areaVariant{name: p.Area, created: p.CreatedAt}
			out[p.TenantID][lower] = append(out[p.TenantID][lower], v)
		}
		if p.DeletedAt == nil {
			v.used++
		}
		if p.CreatedAt.Before(v.created) {
			v.created = p.CreatedAt
		}
	}
	return out, cur.Err()
}

// pickCanonical chooses the spelling to keep: most used, ties to the one
// created first, then alphabetical so the choice is deterministic.
func pickCanonical(variants []*areaVariant) string {
	best := slices.Clone(variants)
	slices.SortFunc(best, func(a, b *areaVariant) int {
		if a.used != b.used {
			return b.used - a.used
		}
		if !a.created.Equal(b.created) {
			return a.created.Compare(b.created)
		}
		return strings.Compare(a.name, b.name)
	})
	return strings.TrimSpace(best[0].name)
}

// renameProjectAreas sets the canonical spelling on every project whose
// spelling differs (deleted projects too, so restoring one stays consistent).
func renameProjectAreas(ctx context.Context, session *mg.Session, tenantID string, groups map[string][]*areaVariant, canon map[string]string) error {
	for lower, variants := range groups {
		for _, v := range variants {
			if v.name == canon[lower] {
				continue
			}
			_, err := session.Collection("projects").UpdateMany(ctx,
				bson.D{{Key: "tenantID", Value: tenantID}, {Key: "area", Value: v.name}},
				bson.D{{Key: "$set", Value: bson.D{{Key: "area", Value: canon[lower]}}}})
			if err != nil {
				return fmt.Errorf("rename area %q to %q on %s: %w", v.name, canon[lower], tenantID, err)
			}
		}
	}
	return nil
}
