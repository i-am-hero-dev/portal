package view_test

import (
	"context"
	"testing"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	projectmocks "iamhero.dev/internal/project/mocks"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/handlers/view"
	viewmocks "iamhero.dev/internal/task/handlers/view/mocks"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

const (
	linkURL = "https://example.com/doc"
	refURL  = "https://github.com/acme/app/issues/7"
)

// desk is every route of the task page that changes data, over mocks of the
// services that answer only the tenant of alice.
type desk struct {
	app     *fiber.App
	task    *model.Task
	comment *model.Comment
	other   string   // the task a move names as the new parent
	asked   []string // every call of a service
	done    []string // the changes it was asked for and did

	svc      *mocks.Service
	comments *mocks.CommentService
	links    *mocks.LinkConfirmer
	editor   *mocks.ScenarioEditor
	checks   *mocks.ProdChecker
	answers  *mocks.QuestionDesk
	mover    *viewmocks.ParentMover
	projects *projectmocks.Service
}

// call records a call and refuses it to another tenant.
func (d *desk) call(ctx context.Context, name string, changes bool) error {
	d.asked = append(d.asked, name)
	if tenant.Get(ctx) != alice {
		return task.ErrTaskNotFound
	}
	if changes {
		d.done = append(d.done, name)
	}
	return nil
}

func (d *desk) answer(ctx context.Context, name string, changes bool) (*model.Task, error) {
	if err := d.call(ctx, name, changes); err != nil {
		return nil, err
	}
	return d.task, nil
}

// ids fill the ":id" and the like of a route and "{project}" of a form.
func (d *desk) ids() map[string]string {
	return map[string]string{":id": d.task.ID.Hex(), ":commentID": d.comment.ID.Hex(), ":sid": "S1", ":qid": "Q1", ":index": "0",
		"{project}": d.task.ProjectID.Hex(), "{other}": d.other, "{task}": d.task.ID.Hex()}
}

// newDesk makes the desk. The calls that expect names answer before its own.
func newDesk(t *testing.T, expect ...func(*desk)) *desk {
	t.Helper()
	parent := bson.NewObjectID()
	d := &desk{
		task: &model.Task{
			ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), ParentTaskID: &parent, Key: "DEMO-3", Title: "The task",
			Status: model.StatusReview, Links: []model.Link{{URL: linkURL}}, References: []model.Reference{{URL: refURL}},
			Scenarios: []model.Scenario{{ID: "S1", Text: scenario}},
			Questions: []model.Question{{ID: "Q1", Text: "Which color?", Recommended: "Blue"}},
		},
		other:   bson.NewObjectID().Hex(),
		comment: &model.Comment{ID: bson.NewObjectID(), Body: "a comment"},
		svc:     mocks.NewService(t), comments: mocks.NewCommentService(t), links: mocks.NewLinkConfirmer(t),
		editor: mocks.NewScenarioEditor(t), checks: mocks.NewProdChecker(t), answers: mocks.NewQuestionDesk(t),
		mover: viewmocks.NewParentMover(t), projects: projectmocks.NewService(t),
	}
	for _, add := range expect {
		add(d)
	}
	d.wireTasks()
	d.wireOthers()

	svc := struct {
		*mocks.Service
		*mocks.LinkConfirmer
	}{d.svc, d.links}
	editor := struct {
		*mocks.ScenarioEditor
		*mocks.ProdChecker
	}{d.editor, d.checks}
	log := zap.NewNop()
	d.app = newApp()
	view.New(svc, d.projects, log).WithComments(d.comments).RegisterRoutes(d.app)
	view.NewCommentHandler(d.comments, svc, log).RegisterRoutes(d.app)
	view.NewReferenceHandler(svc, log).RegisterRoutes(d.app)
	view.NewLinkHandler(svc, log).RegisterRoutes(d.app)
	view.NewScenarioHandler(svc, editor, d.comments).RegisterRoutes(d.app)
	view.NewQuestionHandler(svc, d.answers, d.comments, nil, log).RegisterRoutes(d.app)
	view.NewSourceHandler(svc).RegisterRoutes(d.app)
	view.NewParentHandler(svc, d.mover).RegisterRoutes(d.app)
	view.NewAssigneeHandler(svc, nil, log).RegisterRoutes(d.app)
	return d
}
