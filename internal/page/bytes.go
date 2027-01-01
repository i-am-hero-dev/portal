package page

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
)

const pageCacheBytes = 64 << 20

// Bytes reads a page's immutable version after its metadata lookup.
func (s *Service) Bytes(ctx context.Context, p *Page) ([]byte, error) {
	key := ""
	if p.SHA256 != "" {
		key = p.TenantID + ":" + p.SHA256
	}
	return s.cache.Read(ctx, key, func(ctx context.Context) ([]byte, error) {
		return s.blobs.Get(ctx, p.StorageKey)
	})
}

// WithObjectDeletion schedules cleanup of external objects in the waiter.
func (s *Service) WithObjectDeletion(deleteObject func(context.Context, string) error) *Service {
	s.deleteObject = deleteObject
	return s
}

// dropBytes removes an object that no record points at. With R2 this queues a
// workflow that retries; if even that fails, the log names the orphan.
func (s *Service) dropBytes(ctx context.Context, key string) {
	remove := s.deleteObject
	if remove == nil {
		remove = s.blobs.Delete
	}
	if err := remove(context.WithoutCancel(ctx), key); err != nil {
		logctx.L(ctx, s.log).Warn("page object left in storage", zap.String("key", key), zap.Error(err))
	}
}

// tell pushes a page-list change to open pages: the task's, or for a public page
// (no task, an empty id) the list in the settings.
func (s *Service) tell(tenantID string, taskID bson.ObjectID) {
	if s.notify == nil {
		return
	}
	id := ""
	if !taskID.IsZero() {
		id = taskID.Hex()
	}
	s.notify(tenantID, id)
}
