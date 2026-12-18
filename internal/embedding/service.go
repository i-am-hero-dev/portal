package embedding

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
)

// maxTextRunes caps what is embedded per task: the title and the start of the
// description carry the topic, a long description only costs model time, and
// the text travels in the workflow input.
const maxTextRunes = 1000

// queryTimeout bounds the one synchronous call, embedding the search query.
// Past it the search answers with keywords only.
const queryTimeout = 3 * time.Second

// Service hands out task vectors to search. It only reads: the vectors are
// filled proactively by the embedding sweep on Temporal (waiter), never by a
// request.
type Service struct {
	client *Client // embeds the search query (one short sync call)
	store  *Store
	log    *zap.Logger
}

// NewService wires the query client and the vector store.
func NewService(c *Client, store *Store, log *zap.Logger) (*Service, error) {
	if c == nil || store == nil || log == nil {
		return nil, fmt.Errorf("embedding: client, store and logger are required")
	}
	return &Service{client: c, store: store, log: log}, nil
}

// TaskText is what gets embedded for a task.
func TaskText(t *taskmodel.Task) string {
	r := []rune(t.Title + "\n" + t.Description)
	if len(r) > maxTextRunes {
		r = r[:maxTextRunes]
	}
	return string(r)
}

// Vectors returns the stored vectors of these tasks, keyed by task id hex.
// A stale vector is still returned (an old description is a better guess
// than none); the sweep replaces it within a few minutes. Errors only cost
// the semantic part, so they are logged, not returned.
func (s *Service) Vectors(ctx context.Context, tasks []*taskmodel.Task) map[string][]float32 {
	ids := make([]bson.ObjectID, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	stored, err := s.store.Get(ctx, ids)
	if err != nil {
		s.log.Warn("load task vectors", zap.Error(err))
		return nil
	}
	out := make(map[string][]float32, len(stored))
	for id, v := range stored {
		out[id] = v.Values
	}
	return out
}

// Query embeds a search query, or returns nil when no endpoint answered in
// time (the caller then ranks by keywords only).
func (s *Service) Query(ctx context.Context, q string) []float32 {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	vecs, err := s.client.Embed(ctx, []string{q})
	if err != nil {
		s.log.Warn("embed query, using keywords only", zap.Error(err))
		return nil
	}
	return vecs[0]
}
