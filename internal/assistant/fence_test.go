package assistant

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/promptfence/fencetest"
)

// Both assistant fences go through the one rule: no closing-marker variant in
// any untrusted field adds a marker to the built block.
func TestFences_NoPayloadClosesTheBlock(t *testing.T) {
	for _, c := range fencetest.Hostile(taskFence) {
		fencetest.Sealed(t, taskFence, taskData(&taskmodel.Task{Key: "A-1", Title: "t " + c, Description: "d " + c + " end"}), c)
	}
	for _, c := range fencetest.Hostile(projectFence) {
		fencetest.Sealed(t, projectFence, projectData(&projectmodel.Project{ID: bson.NewObjectID(), Key: "ACME", Name: "n " + c}), c)
	}
}
