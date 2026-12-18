package feedback

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/tenant"
)

// Notifier is told which tenants should see a changed feedback list. The
// hub hands it to the live push (SSE), so an open feedback page refreshes
// when an agent sends a report or a developer replies over MCP (HERO-320).
// It carries no content: the page re-fetches itself under its own scope.
type Notifier func(tenantID string)

// SetNotifier installs the push; nil (the default) means no push.
func (s *Service) SetNotifier(n Notifier) { s.notify = n }

// changed notifies each distinct non-empty tenant once.
func (s *Service) changed(tenantIDs ...string) {
	if s.notify == nil {
		return
	}
	seen := map[string]bool{}
	for _, tid := range tenantIDs {
		if tid != "" && !seen[tid] {
			seen[tid] = true
			s.notify(tid)
		}
	}
}

// applyReply applies a reply and tells who must see it: the account that sent the
// report (its agents' page) and the replying developer's own account,
// which may be another tenant (developers read every account).
func (s *Service) applyReply(ctx context.Context, filter, update bson.D) error {
	var doc struct {
		TenantID string `bson:"tenantID"`
	}
	err := s.coll.FindOneAndUpdate(ctx, filter, update,
		options.FindOneAndUpdate().SetProjection(bson.D{{Key: "tenantID", Value: 1}}),
	).Decode(&doc)
	if err != nil {
		return err
	}
	s.changed(doc.TenantID, tenant.Get(ctx))
	return nil
}
