// Package storage — task_set_doc.go builds the "$set" document of
// MongoStorage.Update, kept out of mongo_storage.go to hold that file under
// the size limit.
package storage

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// taskSetDoc lists the mutable task fields written by Update. staleAt and
// daysSinceLastChange are intentionally absent: they are managed only by
// MarkStale/ClearStale so a task edit cannot overwrite them.
func taskSetDoc(t *model.Task) bson.D {
	return bson.D{
		{Key: "title", Value: t.Title},
		{Key: "description", Value: t.Description},
		{Key: "status", Value: t.Status},
		{Key: "type", Value: t.Type},
		{Key: "priority", Value: t.Priority},
		{Key: "assigneeID", Value: t.AssigneeID},
		{Key: "parentTaskID", Value: t.ParentTaskID},
		{Key: "dependencyOrder", Value: t.DependencyOrder},
		{Key: "blockedBy", Value: t.BlockedBy},
		{Key: "dependsOn", Value: t.DependsOn},
		{Key: "links", Value: t.Links},
		{Key: "source", Value: t.Source},
		{Key: "deferUntil", Value: t.DeferUntil},
		{Key: "dueAt", Value: t.DueAt},
		{Key: "flagged", Value: t.Flagged},
		{Key: "completedAt", Value: t.CompletedAt},
		{Key: "repeat", Value: t.Repeat},
		{Key: "statusHistory", Value: t.StatusHistory},
		{Key: "lastStatusChangeAt", Value: t.LastStatusChangeAt},
		{Key: "updatedAt", Value: t.UpdatedAt},
	}
}
