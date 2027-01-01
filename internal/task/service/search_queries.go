package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/search"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// SearchQueryService implements task.SearchQueries over the stored
// searchTokens of the tasks.
type SearchQueryService struct{ storage task.SearchStorage }

var _ task.SearchQueries = (*SearchQueryService)(nil)

// NewSearchQueryService wraps the storage.
func NewSearchQueryService(s task.SearchStorage) *SearchQueryService {
	return &SearchQueryService{storage: s}
}

// Candidates turns the query into the terms the ranker would match (the same
// tokenizer and stemmer) and reads the tasks holding any of them, or all with the
// status the query names.
func (s *SearchQueryService) Candidates(ctx context.Context, query string) ([]*model.Task, error) {
	words, status := search.SplitStatus(query)
	exact, prefixes := search.CandidateTerms(words)
	if len(exact)+len(prefixes) == 0 && status == "" {
		return []*model.Task{}, nil
	}
	return s.storage.FindSearchCandidates(ctx, exact, prefixes, status, task.MaxSearchCandidates)
}

// OpenCandidates treats status directives as ordinary words in a proposed title.
func (s *SearchQueryService) OpenCandidates(ctx context.Context, projectID bson.ObjectID, title string) ([]*model.Task, error) {
	exact, prefixes := search.CandidateTerms(title)
	if len(exact)+len(prefixes) == 0 {
		return []*model.Task{}, nil
	}
	return s.storage.FindOpenCandidates(ctx, projectID, exact, prefixes, task.MaxSearchCandidates)
}

// ByKeys reads the tasks with these keys in one query.
func (s *SearchQueryService) ByKeys(ctx context.Context, keys []string) ([]*model.Task, error) {
	if len(keys) == 0 {
		return []*model.Task{}, nil
	}
	return s.storage.FindByKeys(ctx, keys)
}

// ByIDs reads the tasks in one query and puts them in the order of ids.
func (s *SearchQueryService) ByIDs(ctx context.Context, ids []bson.ObjectID) ([]*model.Task, error) {
	if len(ids) == 0 {
		return []*model.Task{}, nil
	}
	found, err := s.storage.FindByIDsScoped(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[bson.ObjectID]*model.Task, len(found))
	for _, t := range found {
		byID[t.ID] = t
	}
	out := make([]*model.Task, 0, len(found))
	for _, id := range ids {
		if t := byID[id]; t != nil {
			out = append(out, t)
		}
	}
	return out, nil
}
