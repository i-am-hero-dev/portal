package service

import (
	"context"
	"strings"

	"iamhero.dev/internal/project/model"
	"iamhero.dev/internal/wal"
	"iamhero.dev/pkg/errx"
)

// ProjectLister lists the projects the caller can see (the rule
// list_projects uses, which applies the token's areas).
type ProjectLister interface {
	List(ctx context.Context) ([]*model.Project, error)
}

// VisibleProjects says a project exists for the caller when the project list
// the caller sees holds its key.
type VisibleProjects struct {
	Projects ProjectLister
}

var _ wal.ProjectChecker = VisibleProjects{}

// Check returns errx.NotFound unless the project is visible.
func (v VisibleProjects) Check(ctx context.Context, key string) error {
	list, err := v.Projects.List(ctx)
	if err != nil {
		return err
	}
	for _, p := range list {
		if strings.EqualFold(p.Key, key) {
			return nil
		}
	}
	return errx.NotFound("project not found: " + key)
}
