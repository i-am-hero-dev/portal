package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

// A cancelled task without a reason gets the one of its last change; every
// other task stays as it is, also after a second run.
func TestCancelReasons(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	ses := dockermongo.OwnDatabase(t)
	ctx := context.Background()

	to := func(status, reason string) bson.M { return bson.M{"to": status, "reason": reason} }
	tasks := map[string]struct {
		doc  bson.M
		want any
	}{
		"cancelled twice":    {bson.M{"status": "cancelled", "statusHistory": bson.A{to("cancelled", "old"), to("todo", ""), to("cancelled", "duplicate")}}, "duplicate"},
		"empty reason":       {bson.M{"status": "cancelled", "cancelReason": "", "statusHistory": bson.A{to("cancelled", "$price is wrong")}}, "$price is wrong"},
		"has its reason":     {bson.M{"status": "cancelled", "cancelReason": "mine", "statusHistory": bson.A{to("cancelled", "other")}}, "mine"},
		"reopened":           {bson.M{"status": "todo", "statusHistory": bson.A{to("cancelled", "old"), to("todo", "")}}, nil},
		"history is silent":  {bson.M{"status": "cancelled", "statusHistory": bson.A{bson.M{"to": "cancelled"}}}, nil},
		"reason is no text":  {bson.M{"status": "cancelled", "statusHistory": bson.A{bson.M{"to": "cancelled", "reason": bson.M{"x": 1}}}}, nil},
		"no history":         {bson.M{"status": "cancelled"}, nil},
		"history is null":    {bson.M{"status": "cancelled", "statusHistory": nil}, nil},
		"last is not cancel": {bson.M{"status": "cancelled", "statusHistory": bson.A{to("done", "a note")}}, nil},
	}
	for name, task := range tasks {
		task.doc["_id"] = name
		_, err := ses.Collection("tasks").InsertOne(ctx, task.doc)
		require.NoError(t, err)
	}
	for range 2 {
		require.NoError(t, migrations.CancelReasons(ses, zap.NewNop()).Up(ctx))
		for name, task := range tasks {
			var got bson.M
			require.NoError(t, ses.Collection("tasks").FindOne(ctx, bson.M{"_id": name}).Decode(&got))
			assert.Equal(t, task.want, got["cancelReason"], name)
		}
	}
}
