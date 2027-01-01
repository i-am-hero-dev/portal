//go:build integration

package storage_test

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/mock"

	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/internal/page/mocks"
	"iamhero.dev/pkg/utc"
)

// auditRows is what a mocked audit log was given, newest first, as the real log lists it.
type auditRows struct {
	mu   sync.Mutex
	rows []*auditmodel.AuditEntry
}

func newAudit(t *testing.T) (*mocks.AuditLog, *auditRows) {
	t.Helper()
	log, kept := mocks.NewAuditLog(t), &auditRows{}
	log.EXPECT().Insert(mock.Anything, mock.Anything).Run(func(_ context.Context, a *auditmodel.Audit) {
		kept.mu.Lock()
		defer kept.mu.Unlock()
		kept.rows = slices.Insert(kept.rows, 0, &auditmodel.AuditEntry{From: a.From, To: a.To, ObjectResource: a.ObjectResource,
			ObjectAction: a.ObjectAction, UserID: a.UserID, ObjectID: a.ObjectID, CreatedAt: utc.Now()})
	}).Maybe()
	log.EXPECT().List(mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, f *auditmodel.Filter) ([]*auditmodel.AuditEntry, int64, error) {
			kept.mu.Lock()
			defer kept.mu.Unlock()
			var out []*auditmodel.AuditEntry
			for _, r := range kept.rows {
				if r.ObjectResource == f.ObjectResource && r.ObjectID == f.ObjectID {
					out = append(out, r)
				}
			}
			return out, int64(len(out)), nil
		}).Maybe()
	return log, kept
}
