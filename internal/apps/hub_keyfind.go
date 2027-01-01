package apps

import (
	"context"
	"errors"
	"fmt"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/tenants"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// keyFinder looks task and project keys up across the tenants of one person.
// Keys are unique per tenant only, so the same key may name something in each
// of a person's workspaces. It asks only the tenants the person belongs to
// (the registry lists them), one by one, each through the ordinary service
// call under that tenant: no tenant filter is bypassed.
type keyFinder struct {
	tenants  tenants.Service
	tasks    task.Service
	projects project.Service
}

var _ task.KeyFinder = (*keyFinder)(nil)

func newKeyFinder(t tenants.Service, tasks task.Service, projects project.Service) *keyFinder {
	return &keyFinder{tenants: t, tasks: tasks, projects: projects}
}

// IsMember is the registry's membership check.
func (f *keyFinder) IsMember(ctx context.Context, tenantID, userID string) (bool, error) {
	return f.tenants.IsMember(ctx, tenantID, userID)
}

// FindTask lists the person's tenants where key names a task, personal first.
func (f *keyFinder) FindTask(ctx context.Context, userID, key string) ([]task.TenantTask, error) {
	choices, err := f.tenants.Choices(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list tenants: %w", err)
	}
	var hits []task.TenantTask
	for _, ch := range choices {
		t, err := f.tasks.GetByKey(tenant.Set(ctx, ch.ID), key)
		if isNotFound(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("look up %s in a tenant: %w", key, err)
		}
		hits = append(hits, task.TenantTask{TenantID: ch.ID, TenantName: choiceName(ch), TaskID: t.ID.Hex(), Title: t.Title})
	}
	return hits, nil
}

// ProjectKeyElsewhere reports whether another tenant of the person (not the
// current one) already has a project with this key.
func (f *keyFinder) ProjectKeyElsewhere(ctx context.Context, userID, key string) (bool, error) {
	choices, err := f.tenants.Choices(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("list tenants: %w", err)
	}
	current := tenant.Get(ctx)
	for _, ch := range choices {
		if ch.ID == current {
			continue
		}
		list, err := f.projects.List(tenant.Set(ctx, ch.ID))
		if err != nil {
			return false, fmt.Errorf("list projects of a tenant: %w", err)
		}
		for _, p := range list {
			if p.Key == key {
				return true, nil
			}
		}
	}
	return false, nil
}

func isNotFound(err error) bool {
	var de *errx.Error
	return errors.As(err, &de) && de.Kind() == errx.KindNotFound
}

// choiceName is the tenant's name as people see it ("Personal" for their own).
func choiceName(c tenants.Choice) string {
	if c.Personal {
		return "Personal"
	}
	return c.Name
}
