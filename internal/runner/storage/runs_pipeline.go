package storage

import (
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

// pipelineFilter matches the runs a runner with these pipelines may take:
// every run that is not auto (no pipeline), and auto runs whose pipeline it
// has. An auto run with no pipeline field (made before pipelines existed)
// is DefaultPipeline. A run asking for a pipeline no machine has stays
// queued rather than running another one.
func pipelineFilter(pipelines []string) bson.D {
	or := bson.A{
		bson.D{{Key: "mode", Value: bson.D{{Key: "$ne", Value: model.ModeAuto}}}},
		bson.D{{Key: fieldPipeline, Value: bson.D{{Key: "$in", Value: pipelines}}}},
	}
	if slices.Contains(pipelines, model.DefaultPipeline) {
		or = append(or, bson.D{{Key: fieldPipeline, Value: bson.D{{Key: "$in", Value: bson.A{nil, ""}}}}})
	}
	return bson.D{{Key: "$or", Value: or}}
}
