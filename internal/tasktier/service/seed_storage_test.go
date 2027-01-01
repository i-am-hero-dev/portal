package service_test

import (
	taskstorage "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/tasktier/service"
)

// The service finds these writes by a type assertion, which no compiler checks in production.
var (
	_ service.SeedWriter      = (*taskstorage.MongoStorage)(nil)
	_ service.PredictedWriter = (*taskstorage.MongoStorage)(nil)
)
