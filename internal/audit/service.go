// Package audit provides audit logging for tracking changes to domain objects.
package audit

import (
	"context"

	"iamhero.dev/internal/audit/model"
)

// Service defines write operations for audit logging.
type Service interface {
	Insert(ctx context.Context, audit *model.Audit)
}

// Reader defines read operations for audit logs.
type Reader interface {
	List(ctx context.Context, filter *model.Filter) ([]*model.AuditEntry, int64, error)
	FindByID(ctx context.Context, id string) (*model.AuditEntry, error)
	GetResourceTypes(ctx context.Context) ([]string, error)
}

// Storage combines Service and Reader with index setup.
type Storage interface {
	Service
	Reader
	EnsureIndexes(ctx context.Context) error
}

// NoOpService is a no-op implementation of Service.
type NoOpService struct{}

// NewNoOpService creates a no-op audit service.
func NewNoOpService() Service {
	return &NoOpService{}
}

// Insert does nothing.
func (s *NoOpService) Insert(context.Context, *model.Audit) {}
