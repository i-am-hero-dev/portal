package contexts

import "go.uber.org/zap"

// NewServiceOn builds a service on the given registry and collections.
func NewServiceOn(store Registry, rows Rows, tasks Tasks) *Service {
	return &Service{store: store, rows: rows, tasks: tasks, log: zap.NewNop()}
}
