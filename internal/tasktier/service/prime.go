package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"golang.org/x/sync/errgroup"

	"iamhero.dev/internal/tasktier"
)

// Prime loads what resolving the given projects needs, in a fixed number of
// queries however many there are: their tier rows, file-cache rows and repos,
// and the user's own set. The lookups that follow (Active, ProjectTierNames,
// GatesOnForProject) find it in the render memo and ask the database nothing,
// and a second call loads only what the first did not.
// Outside a list render (no memo) it does nothing, and a store without the
// batch readers is left to the per-project lookups.
func (s *Service) Prime(ctx context.Context, projectIDs []bson.ObjectID) error {
	memo := tasktier.RenderMemoOf(ctx)
	if memo == nil || len(projectIDs) == 0 {
		return nil
	}
	// Independent reads, so they run at the same time.
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		_, err := s.ownSet(gctx)
		return err
	})
	g.Go(func() error { return s.PrimeGates(gctx, projectIDs) })
	if b, ok := s.reads.(tasktier.ReadBatch); ok {
		g.Go(func() error {
			if err := primeEach(gctx, projectIDs, memo.Read, b.GetMany, memo.SetRead); err != nil {
				return fmt.Errorf("read tier file caches: %w", err)
			}
			return nil
		})
	}
	if b, ok := s.repos.(tasktier.RepoBatch); ok {
		g.Go(func() error {
			if err := primeEach(gctx, projectIDs, memo.Repo, b.ProjectReposFor, memo.SetRepo); err != nil {
				return fmt.Errorf("read project repos: %w", err)
			}
			return nil
		})
	}
	return g.Wait()
}

// PrimeGates loads only the tier rows of the projects, in one query: enough for
// GatesOnForProject, so a page whose projects have no gates reads nothing else.
func (s *Service) PrimeGates(ctx context.Context, projectIDs []bson.ObjectID) error {
	memo := tasktier.RenderMemoOf(ctx)
	b, ok := s.sets.(tasktier.ProjectRowBatch)
	if memo == nil || !ok {
		return nil
	}
	if err := primeEach(ctx, projectIDs, memo.Row, b.Projects, memo.SetRow); err != nil {
		return fmt.Errorf("read project tier rows: %w", err)
	}
	return nil
}

// primeEach reads the projects the memo does not know yet and remembers each,
// also the ones that have nothing stored.
func primeEach[T any](ctx context.Context, projectIDs []bson.ObjectID,
	known func(bson.ObjectID) (T, bool),
	read func(context.Context, []bson.ObjectID) (map[bson.ObjectID]T, error),
	remember func(bson.ObjectID, T),
) error {
	var ids []bson.ObjectID
	seen := map[bson.ObjectID]bool{}
	for _, id := range projectIDs {
		if _, done := known(id); !done && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	got, err := read(ctx, ids)
	if err != nil {
		return err
	}
	for _, id := range ids {
		remember(id, got[id])
	}
	return nil
}
