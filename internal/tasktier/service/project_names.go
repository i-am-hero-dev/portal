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
//
// reading are the projects whose tier file was never read: they have names, but
// nobody knows them yet.
func (s *Service) ProjectTierNames(ctx context.Context, projectIDs []bson.ObjectID) (names []string, reading []bson.ObjectID, err error) {
	if err := s.Prime(ctx, projectIDs); err != nil {
		return nil, nil, err
	}
	for _, id := range projectIDs {
		repo, err := s.projectRepo(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		if repo == "" {
			continue
		}
		active, err := s.Active(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		if active.Reading {
			reading = append(reading, id)
		}
		for _, n := range active.Set.Names() {
			if n != tasktier.Unknown && !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	return names, reading, nil
}
