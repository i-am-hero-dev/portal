package attachment

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/worker"

	"iamhero.dev/internal/objectjob"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

func RegisterDirectUploads(w worker.Worker, svc *Service) {
	objectjob.RegisterStaging(w, "attachments", svc.verifyDirect,
		func(ctx context.Context, in DirectInput, reason string) error {
			return svc.finishDirect(ctx, in, "failed", reason)
		},
		func(ctx context.Context, in DirectInput) error {
			return svc.blobs.Delete(ctx, directKey(in.LinkID))
		})
	objectjob.RegisterExpiry(w, "attachments", svc.dropHeld)
}

func (s *Service) directLink(ctx context.Context, in DirectInput) (*uploadLink, error) {
	var l uploadLink
	err := s.links().FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: in.LinkID}, {Key: "direct.key", Value: directKey(in.LinkID)}})).Decode(&l)
	return &l, err
}

func (s *Service) finishDirect(ctx context.Context, in DirectInput, state, reason string) error {
	_, err := s.links().UpdateOne(tenant.Set(ctx, in.TenantID),
		bson.D{{Key: "_id", Value: in.LinkID}, {Key: "tenantID", Value: in.TenantID}, {Key: "direct.state", Value: "pending"}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "direct.state", Value: state}, {Key: "direct.error", Value: reason}}}})
	return err
}
