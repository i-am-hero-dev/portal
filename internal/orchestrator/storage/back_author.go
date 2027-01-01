package storage

import (
	"context"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// sentBack is a task with a standing back, and the hand-over it is about.
type sentBack struct {
	task     bson.ObjectID
	at       time.Time
	handOver *taskmodel.Comment
}

// newSentBack is nil when the task has no standing back of a review or a conflict, or no
// hand-over that it is about.
func newSentBack(t *taskmodel.Task, comments []taskmodel.Comment, heads []string) *sentBack {
	task := t.ID
	var said []*taskmodel.Comment
	for i := range comments {
		if comments[i].TaskID == task {
			said = append(said, &comments[i])
		}
	}
	last := standingVerdict(said, heads)
	if last == nil {
		return conflictSentBack(t, said)
	}
	h := taskmodel.HandOverOf(said, last)
	if h == nil {
		return nil
	}
	return &sentBack{task: task, at: last.Published(), handOver: h}
}

// conflictSentBack is about the last hand-over before the move for the conflict.
func conflictSentBack(t *taskmodel.Task, said []*taskmodel.Comment) *sentBack {
	at, ok := t.ConflictBack()
	if !ok {
		return nil
	}
	var h *taskmodel.Comment
	for _, c := range said {
		if c.Report != nil && c.Report.State == taskmodel.ReportReadyForReview && c.CreatedAt.Before(at) && (h == nil || c.CreatedAt.After(h.CreatedAt)) {
			h = c
		}
	}
	if h == nil {
		return nil
	}
	return &sentBack{task: t.ID, at: at, handOver: h}
}

// author is the session that wrote the reviewed commit, "" when that is not certain. The
// calls of an agent name its process, so the one that reported is known by them. When
// several sessions ran in that process, or none is known, it is the only one (of them)
// that held the task at that very moment.
func (b *sentBack) author(held []eventmodel.Interval, sessions []eventmodel.Session) string {
	var reported []string
	for i := range sessions {
		if s := &sessions[i]; s.Holds(b.handOver.AuthorID) && !s.CreatedAt.After(b.handOver.CreatedAt) {
			reported = append(reported, s.SessionID)
		}
	}
	if len(reported) == 1 {
		return reported[0]
	}
	at, author := b.handOver.CreatedAt, ""
	for i := range held {
		iv := &held[i]
		if iv.TaskID != b.task || iv.From.After(at) || iv.To != nil && iv.To.Before(at) {
			continue
		}
		if len(reported) > 0 && !slices.Contains(reported, iv.SessionID) {
			continue
		}
		if author != "" && author != iv.SessionID {
			return "" // two held it
		}
		author = iv.SessionID
	}
	return author
}

// sessionsOfActors are the sessions that made calls under one of these ids, closed ones too.
func (e *Events) sessionsOfActors(ctx context.Context, actors []string) ([]eventmodel.Session, error) {
	var calls, names []string
	for _, id := range actors {
		if _, name, ok := strings.Cut(id, "#"); ok && name != "" {
			calls, names = append(calls, id), append(names, name) // Codex and Pi are named by the session id
		}
	}
	if len(calls) == 0 {
		return nil, nil
	}
	return find[eventmodel.Session](ctx, e.sessions, bson.D{{Key: opOr, Value: bson.A{
		bson.D{{Key: "mcpCallers", Value: bson.D{{Key: opIn, Value: calls}}}},
		bson.D{{Key: fieldSession, Value: bson.D{{Key: opIn, Value: names}}}},
	}}}, fieldSession, "mcpCallers", fieldCreated)
}
