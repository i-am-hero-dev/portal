package inboxtriage

import (
	"context"
	"fmt"
	"sort"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// ContextTag is one context of the tenant's registry as the model sees it:
// the plain tag and what it means. The model picks plain tags only from
// these; before, it was shown the tags in use and invented its own (it kept
// suggesting "agent", which is no longer a context), and accepting such a
// suggestion in the web registered the made-up context again.
type ContextTag struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// maxContexts is how many registry contexts the model is shown, most
// similar to the item first.
const maxContexts = 30

// registry reads the tenant's contexts and orders them by how many words of
// the item share a stem with the context's name and description (the same
// cheap measure as the nearby tasks; no model call). Ties keep name order.
func (s *Store) registry(ctx context.Context, tenantID, text string) ([]ContextTag, error) {
	if s.contexts == nil {
		return nil, nil
	}
	cur, err := s.contexts.Find(ctx, bson.D{{Key: "tenantID", Value: tenantID}},
		options.Find().SetSort(bson.D{{Key: "name", Value: 1}}).SetLimit(500).
			SetProjection(bson.D{{Key: "name", Value: 1}, {Key: "description", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find contexts: %w", err)
	}
	var all []ContextTag
	if err := cur.All(ctx, &all); err != nil {
		return nil, fmt.Errorf("decode contexts: %w", err)
	}
	want := words(text)
	score := make(map[string]int, len(all))
	for i := range all {
		all[i].Description = cut(all[i].Description, maxDescRunes)
		score[all[i].Name] = overlap(want, words(all[i].Name+" "+all[i].Description))
	}
	sort.SliceStable(all, func(i, j int) bool { return score[all[i].Name] > score[all[j].Name] })
	if len(all) > maxContexts {
		all = all[:maxContexts]
	}
	return all, nil
}
