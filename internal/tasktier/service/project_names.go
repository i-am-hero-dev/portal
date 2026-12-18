package service

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
)

// ProjectTierNames returns the tier names in force for the given projects,
// without repeats, in the order their sets give them. Only projects with a
// confirmed repo count, since the others have no tier. It answers "which names
// may a list be filtered by here" from the projects themselves, so the answer
// does not change when the last task leaves a view.
func (s *Service) ProjectTierNames(ctx context.Context, projectIDs []bson.ObjectID) ([]string, error) {
	var names []string
	for _, id := range projectIDs {
		repo, err := s.repos.ProjectRepo(ctx, id)
		if err != nil {
			return nil, err
		}
		if repo == "" {
			continue
		}
		active, err := s.Active(ctx, id)
		if err != nil {
			return nil, err
		}
		for _, n := range active.Set.Names() {
			if n != tasktier.Unknown && !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	return names, nil
}
