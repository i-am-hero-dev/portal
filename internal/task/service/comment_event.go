package service

import "iamhero.dev/internal/task/model"

// commentEvent is the payload of the comment events. t is the comment's task,
// nil when it was not read. The parent is named only for a review or a report:
// these change a row of the parent's Subtasks list (what a reviewed subtask
// waits for), other comments do not.
func commentEvent(c *model.Comment, t *model.Task) map[string]string {
	e := map[string]string{
		"commentID": c.ID.Hex(),
		"taskID":    c.TaskID.Hex(),
		"authorID":  c.AuthorID,
		"type":      c.Type,
	}
	if t != nil && t.ParentTaskID != nil && movesReview(c.Type) {
		e["parentTaskID"] = t.ParentTaskID.Hex()
	}
	return e
}

// movesReview: a comment of this type can change what a task in review waits for.
func movesReview(commentType string) bool {
	return commentType == model.CommentReview || commentType == model.CommentReport
}
