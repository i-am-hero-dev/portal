package embedding

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
)

// maxTextRunes caps what is embedded per task: the title and the start of the
// description carry the topic, a long description only costs model time, and
// the text travels in the workflow input.
const maxTextRunes = 1000

// Service hands out task vectors to search. It only reads: the vectors are
// filled proactively by the embedding sweep on Temporal (waiter), never by a
// request.
type Service struct {
	store *Store
	log   *zap.Logger
}

// NewService wires the vector store. It never embeds: search queries are
// embedded by the SemanticSearch workflow in the waiter (Semantic).
func NewService(store *Store, log *zap.Logger) (*Service, error) {
	if store == nil || log == nil {
		return nil, fmt.Errorf("embedding: store and logger are required")
	}
	return &Service{store: store, log: log}, nil
}

// TaskText is what gets embedded for a task.
func TaskText(t *taskmodel.Task) string {
	r := []rune(t.Title + "\n" + t.Description)
	if len(r) > maxTextRunes {
		r = r[:maxTextRunes]
	}
	return string(r)
}

// Related returns the stored related tasks of taskID (see Store.Related).
func (s *Service) Related(ctx context.Context, taskID bson.ObjectID) (ids []bson.ObjectID, scores []float64, ok bool, err error) {
	return s.store.Related(ctx, taskID)
}
