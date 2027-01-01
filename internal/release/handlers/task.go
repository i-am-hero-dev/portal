package handlers

import (
	"context"
	"errors"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/internal/release/views"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Tasks loads a task of the person; one they cannot see is not found.
type Tasks interface {
	GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
}

// Records reads the delivery record of a task, delivery.ErrNotFound without one,
// and puts an open pull request of a project on hold.
type Records interface {
	Get(ctx context.Context, taskID bson.ObjectID) (*deliverymodel.Delivery, error)
	HoldPR(ctx context.Context, projectID bson.ObjectID, repo string, number int, reason string) (*deliverymodel.PR, error)
	ClearPRHold(ctx context.Context, projectID bson.ObjectID, holdID string, ofAgent bool) (*deliverymodel.PR, *deliverymodel.PRHold, error)
	AskBuild(ctx context.Context, projectID bson.ObjectID, repo string, number int, sha string) error
}

// TaskReleases is what the row needs of the release service.
type TaskReleases interface {
	Releases
	ApproveTask(ctx context.Context, projectID bson.ObjectID, sha, taskKey string, wide bool) (*release.State, error)
	PullsOf(ctx context.Context, rec *deliverymodel.Delivery) ([]release.Pull, error)
}

// Task serves where the commits of one task stand, with the owner's marks.
type Task struct {
	releases TaskReleases
	tasks    Tasks
	records  Records
}

// NewTask creates the handler.
func NewTask(releases TaskReleases, tasks Tasks, records Records) *Task {
	return &Task{releases: releases, tasks: tasks, records: records}
}

// RegisterRoutes mounts it on the session group, like the card: an API token
// cannot approve here.
func (h *Task) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/release", h.on(nil))
	r.Post("/tasks/:id/release/marks", h.on(h.mark))
	r.Post("/tasks/:id/release/marks/:mark/clear", h.on(h.clearMark))
	r.Post("/tasks/:id/release/pulls/build", h.on(h.build))
	r.Post("/tasks/:id/release/pulls/holds", h.on(h.holdPull))
	r.Post("/tasks/:id/release/pulls/holds/:hold/clear", h.on(h.clearPull))
}

// on loads the task, does the change, if any, and draws the release row, or the
// commits of the question that q names. A change that knows the state after it
// returns it, so that it is not read twice.
func (h *Task) on(change func(c fiber.Ctx, t *taskmodel.Task) (st *release.State, said string, err error)) fiber.Handler {
	return func(c fiber.Ctx) error {
		t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
		if err != nil {
			return err
		}
		v := &views.TaskView{TaskID: t.ID.Hex(), TaskKey: t.Key, ProjectID: t.ProjectID.Hex()}
		if qid := c.FormValue("q"); qid != "" {
			q := t.Question(qid)
			if q == nil || len(q.Commits) == 0 {
				return errx.NotFound("no commits to approve in this question")
			}
			v.Question, v.Asked = q.ID, q.Commits
		}
		said := ""
		if change != nil {
			if v.State, said, err = change(c, t); err != nil {
				return err
			}
		}
		if v.State == nil {
			if v.State, err = h.releases.Candidate(c.Context(), t.ProjectID); err != nil {
				return err
			}
		}
		c.Set("Content-Type", "text/html; charset=utf-8")
		if v.Question != "" {
			return views.Said(views.QuestionCommits(v), said).Render(c.Context(), c)
		}
		if v.Record, err = h.records.Get(c.Context(), t.ID); err != nil && !errors.Is(err, delivery.ErrNotFound) {
			return err
		}
		if v.Pulls, err = h.releases.PullsOf(c.Context(), v.Record); err != nil {
			return err
		}
		return views.Said(views.TaskRow(v), said).Render(c.Context(), c)
	}
}

func (h *Task) mark(c fiber.Ctx, t *taskmodel.Task) (*release.State, string, error) {
	sha := c.FormValue("sha")
	switch c.FormValue("kind") {
	case model.KindHold:
		_, err := h.releases.Hold(c.Context(), t.ProjectID, sha, c.FormValue("reason"))
		return nil, "The commit is on hold.", err
	case model.KindApproval:
		covers := c.FormValue(views.CoversField)
		if covers != views.CoversTask && covers != views.CoversCommit { // a page from before the field
			return nil, "", release.ErrOtherScope
		}
		st, err := h.releases.ApproveTask(c.Context(), t.ProjectID, sha, t.Key, covers == views.CoversTask)
		return st, "The commit is approved.", err
	}
	return nil, "", errx.Validation("choose Hold or Approve")
}

func (h *Task) clearMark(c fiber.Ctx, t *taskmodel.Task) (*release.State, string, error) {
	said, err := clearSaid(h.releases.Clear(c.Context(), t.ProjectID, c.Params("mark")))
	return nil, said, err
}

func (h *Task) holdPull(c fiber.Ctx, t *taskmodel.Task) (*release.State, string, error) {
	number, err := strconv.Atoi(c.FormValue("number"))
	if err != nil {
		return nil, "", errx.Validation("name a pull request")
	}
	if _, err = h.records.HoldPR(c.Context(), t.ProjectID, c.FormValue("repo"), number, c.FormValue("reason")); err != nil {
		return nil, "", err
	}
	return nil, "The pull request is on hold.", nil
}

func (h *Task) clearPull(c fiber.Ctx, t *taskmodel.Task) (*release.State, string, error) {
	if _, _, err := h.records.ClearPRHold(c.Context(), t.ProjectID, c.Params("hold"), false); err != nil {
		return nil, "", err
	}
	return nil, "The hold is cleared.", nil
}
