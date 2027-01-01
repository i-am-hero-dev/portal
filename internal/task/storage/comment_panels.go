package storage

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// FindPanelComments reads only the rows and fields a task-page panel uses.
func (s *CommentMongoStorage) FindPanelComments(ctx context.Context, id bson.ObjectID, panel task.CommentPanel) ([]*model.Comment, error) {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "taskID", Value: id}, {Key: "deletedAt", Value: nil}})
	projection := bson.D{{Key: "authorID", Value: 1}, {Key: "authorType", Value: 1}, {Key: "authorName", Value: 1}, {Key: "createdAt", Value: 1}, {Key: "type", Value: 1}}
	find := options.Find().SetSort(bson.D{{Key: fieldCreatedAt, Value: 1}, {Key: "_id", Value: 1}})
	switch panel {
	case task.ActivityComments, task.AgentNotes:
		// The UI shows only a trimmed first line. Compute it before decoding
		// results so long bodies are not copied into the hub.
		body := bson.D{{Key: "$ifNull", Value: bson.A{"$body", ""}}}
		trimmed := bson.D{{Key: "$trim", Value: bson.D{{Key: "input", Value: body}}}}
		lines := bson.D{{Key: "$split", Value: bson.A{trimmed, "\n"}}}
		projection = append(projection, bson.E{Key: "body", Value: bson.D{{Key: "$arrayElemAt", Value: bson.A{lines, 0}}}})
		if panel == task.AgentNotes {
			filter = append(filter, bson.E{Key: "authorType", Value: "agent"},
				bson.E{Key: "type", Value: inCommentTypes(model.CommentProgress, model.CommentBlocker)})
			find.SetSort(bson.D{{Key: fieldCreatedAt, Value: -1}, {Key: "_id", Value: -1}}).SetLimit(5)
		} else {
			projection = append(projection, bson.E{Key: "report.state", Value: 1}, bson.E{Key: "report.summary", Value: 1})
		}
	case task.ReportComments:
		filter = append(filter, bson.E{Key: "$or", Value: bson.A{
			bson.D{{Key: "type", Value: model.CommentReport}, {Key: "report", Value: bson.D{{Key: "$ne", Value: nil}}}},
			bson.D{{Key: "type", Value: model.CommentReview}, {Key: "review", Value: bson.D{{Key: "$ne", Value: nil}}}},
		}})
		projection = append(projection, bson.E{Key: "report", Value: 1}, bson.E{Key: "review", Value: 1})
	default:
		return nil, fmt.Errorf("unknown comment panel %d", panel)
	}
	cursor, err := s.coll.Find(ctx, filter, find.SetProjection(projection))
	if err != nil {
		return nil, fmt.Errorf("find panel comments: %w", err)
	}
	var comments []*model.Comment
	if err := cursor.All(ctx, &comments); err != nil {
		return nil, fmt.Errorf("decode panel comments: %w", err)
	}
	if panel == task.AgentNotes {
		slices.Reverse(comments)
	}
	return comments, nil
}

func inCommentTypes(a, b string) bson.D {
	return bson.D{{Key: "$in", Value: bson.A{a, b}}}
}
