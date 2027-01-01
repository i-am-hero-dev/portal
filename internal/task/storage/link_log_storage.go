// Package storage — link_log_storage.go appends link changes to the task's
// linkHistory inside the same update that rewrites links.
package storage

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// withLinkLog adds a "$push" of entries to linkHistory (newest
// MaxLinkHistory kept) to an update document. No entries: unchanged. The
// push shares the UpdateOne with the "$set" of links, so the list and its
// log cannot disagree.
func withLinkLog(update bson.D, entries []model.LinkChange) bson.D {
	if len(entries) == 0 {
		return update
	}
	each := make(bson.A, len(entries))
	for i, e := range entries {
		each[i] = e
	}
	return append(update, bson.E{Key: opPush, Value: bson.D{{Key: "linkHistory", Value: bson.D{
		{Key: opEach, Value: each},
		{Key: opSlice, Value: -model.MaxLinkHistory},
	}}}})
}
