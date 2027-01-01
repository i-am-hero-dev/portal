package service

import (
	"context"
	"slices"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymocks "iamhero.dev/internal/delivery/mocks"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/reaction"
	reactionmocks "iamhero.dev/internal/reaction/mocks"
	"iamhero.dev/internal/runner"
	runmocks "iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// dispatchMocks is what the worker and the hosted reviews of a dispatchWorld read and write.
type dispatchMocks struct {
	tasks      *reactionmocks.Tasks
	lookup     *svcmocks.Tasks
	reports    *reactionmocks.Reports
	history    *reactionmocks.History
	verdicts   *reactionmocks.TaskVerdicts
	comments   *taskmocks.CommentStorage
	records    *reactionmocks.Records
	requests   *reactionmocks.Requests
	byTask     *reactionmocks.ByTask
	seats      *reactionmocks.SeatRecords
	runs       *runmocks.RunStorage
	commits    *reactionmocks.Commits
	prHeads    *deliverymocks.PRHeads
	liveHeads  *deliverymocks.LiveHeads
	deliveries *deliverymocks.Storage
	settings   *reactionmocks.Settings
	tiers      *reactionmocks.Tiers
	authors    *reactionmocks.AuthorsOf
	budget     *svcmocks.ReviewBudget
	worked     *runmocks.CodexWorked
	machines   *runmocks.Storage
	sessions   *reactionmocks.CodexSessions
	room       *reactionmocks.TaskRoom
	said       *reactionmocks.Said
	owner      *reactionmocks.Owner
}

func newDispatchMocks(w *dispatchWorld) *dispatchMocks {
	t := w.t
	m := &dispatchMocks{
		tasks: reactionmocks.NewTasks(t), lookup: svcmocks.NewTasks(t), reports: reactionmocks.NewReports(t),
		history: reactionmocks.NewHistory(t), verdicts: reactionmocks.NewTaskVerdicts(t), comments: taskmocks.NewCommentStorage(t),
		records: reactionmocks.NewRecords(t), requests: reactionmocks.NewRequests(t), byTask: reactionmocks.NewByTask(t),
		seats: reactionmocks.NewSeatRecords(t), runs: runmocks.NewRunStorage(t), commits: reactionmocks.NewCommits(t),
		prHeads: deliverymocks.NewPRHeads(t), liveHeads: deliverymocks.NewLiveHeads(t), deliveries: deliverymocks.NewStorage(t),
		settings: reactionmocks.NewSettings(t), tiers: reactionmocks.NewTiers(t), authors: reactionmocks.NewAuthorsOf(t),
		budget: svcmocks.NewReviewBudget(t), worked: runmocks.NewCodexWorked(t), machines: runmocks.NewStorage(t),
		sessions: reactionmocks.NewCodexSessions(t), room: reactionmocks.NewTaskRoom(t),
		said: reactionmocks.NewSaid(t), owner: reactionmocks.NewOwner(t),
	}
	w.expectTask(m)
	w.expectComments(m)
	w.expectRecords(m)
	w.expectRuns(m)
	w.expectGitHub(m)
	w.expectProject(m)
	return m
}

func (w *dispatchWorld) readTask(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
	c := *w.task
	return &c, nil
}

func (w *dispatchWorld) expectTask(m *dispatchMocks) {
	id := w.task.ID
	m.tasks.EXPECT().Get(mock.Anything, id).RunAndReturn(w.readTask).Maybe()
	m.tasks.EXPECT().Comment(mock.Anything, id, mock.Anything).Return(nil).Maybe()
	m.tasks.EXPECT().Review(mock.Anything, id, mock.Anything).Return(nil).Maybe()
	m.tasks.EXPECT().RestoreReview(mock.Anything, id).Return(nil).Maybe()
	m.tasks.EXPECT().SendBack(mock.Anything, mock.Anything, mock.Anything).Return(true, nil).Maybe()
	m.lookup.EXPECT().GetByID(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, _ string) (*taskmodel.Task, error) {
		return w.readTask(ctx, id)
	}).Maybe()
}

// verdictComments are the comments that judge the task.
func (w *dispatchWorld) verdictComments(context.Context, []bson.ObjectID) ([]*taskmodel.Comment, error) {
	return slices.DeleteFunc(slices.Clone(w.said), func(c *taskmodel.Comment) bool { return c.Review == nil }), nil
}

func (w *dispatchWorld) handOvers(context.Context, bson.ObjectID) ([]*taskmodel.Comment, error) {
	return []*taskmodel.Comment{w.report}, nil
}

func (w *dispatchWorld) expectComments(m *dispatchMocks) {
	id := w.task.ID
	m.comments.EXPECT().FindByTaskID(mock.Anything, id).RunAndReturn(func(context.Context, bson.ObjectID) ([]*taskmodel.Comment, error) {
		return slices.Clone(w.said), nil
	}).Maybe()
	m.reports.EXPECT().LastHandOver(mock.Anything, id).RunAndReturn(func(context.Context, bson.ObjectID) (*taskmodel.Comment, error) {
		return w.report, nil
	}).Maybe()
	m.reports.EXPECT().Reported(mock.Anything, id).RunAndReturn(func(context.Context, bson.ObjectID) ([]string, error) {
		return taskmodel.ReportedCommits([]*taskmodel.Comment{w.report}), nil
	}).Maybe()
	m.history.EXPECT().HandOvers(mock.Anything, id).RunAndReturn(w.handOvers).Maybe()
	m.history.EXPECT().Verdicts(mock.Anything, mock.Anything).RunAndReturn(w.verdictComments).Maybe()
	m.verdicts.EXPECT().Verdicts(mock.Anything, mock.Anything).RunAndReturn(w.verdictComments).Maybe()
}

// recordOf is the stored record itself.
func (w *dispatchWorld) recordOf(id bson.ObjectID) *reaction.Record {
	i := slices.IndexFunc(w.stored, func(r *reaction.Record) bool { return r.ID == id })
	if i < 0 {
		return nil
	}
	return w.stored[i]
}

func (w *dispatchWorld) records(context.Context, bson.ObjectID) ([]reaction.Record, error) {
	out := make([]reaction.Record, 0, len(w.stored))
	for _, r := range w.stored {
		out = append(out, *r)
	}
	return out, nil
}

func (w *dispatchWorld) expectRecords(m *dispatchMocks) {
	id := w.task.ID
	m.byTask.EXPECT().ByTask(mock.Anything, id).RunAndReturn(w.records).Maybe()
	m.requests.EXPECT().ByTask(mock.Anything, id).RunAndReturn(w.records).Maybe()
	m.seats.EXPECT().ByTask(mock.Anything, id).RunAndReturn(w.records).Maybe()
	m.requests.EXPECT().Retire(mock.Anything, id, mock.Anything, mock.Anything).Return(nil).Maybe()
	m.requests.EXPECT().Request(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, r *reaction.Record) (*reaction.Record, bool, error) {
		for _, have := range w.stored {
			if have.SHA == r.SHA && have.Review == r.Review {
				return have, false, nil
			}
		}
		r.ID, r.CreatedAt = bson.NewObjectID(), utc.Now()
		w.stored = append(w.stored, r)
		return r, true, nil
	}).Maybe()
	e := m.records.EXPECT()
	e.Get(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id bson.ObjectID) (*reaction.Record, error) {
		if r := w.recordOf(id); r != nil {
			c := *r
			return &c, nil
		}
		return nil, reaction.ErrNotFound
	}).Maybe()
	e.AddAttempt(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id bson.ObjectID, _ int, a *reaction.Attempt) (bool, error) {
		if r := w.recordOf(id); r != nil {
			r.Attempts = append(r.Attempts, *a)
		}
		return true, nil
	}).Maybe()
	e.EndAttempt(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(true, nil).Maybe()
	e.GiveUp(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(true, nil).Maybe()
	e.Beside(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	e.Finished(mock.Anything, mock.Anything).Return(nil).Maybe()
	m.seats.EXPECT().Drop(mock.Anything, mock.Anything).Return(nil).Maybe()
	m.seats.EXPECT().Take(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id bson.ObjectID, v *taskmodel.Review, _ time.Time) (bool, error) {
		if r := w.recordOf(id); r != nil {
			r.State, r.Verdict, r.Taken = reaction.StateOK, v, true
		}
		return true, nil
	}).Maybe()
}

func (w *dispatchWorld) expectRuns(m *dispatchMocks) {
	e := m.runs.EXPECT()
	e.Get(mock.Anything, "alice", mock.Anything).RunAndReturn(func(_ context.Context, _ string, id bson.ObjectID) (*model.Run, error) {
		for _, r := range w.runs {
			if r.ID == id {
				return r, nil
			}
		}
		return nil, runner.ErrRunNotFound
	}).Maybe()
	e.LoginLimit(mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe() // no login is at its limit
	e.Create(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, r *model.Run) error {
		if r.Review != nil {
			w.checks++
		}
		w.runs = append(w.runs, r)
		return nil
	}).Maybe()
	e.EndedReviews(mock.Anything, w.task.ID, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
}

func (w *dispatchWorld) expectGitHub(m *dispatchMocks) {
	m.commits.EXPECT().Find(mock.Anything, "alice", "acme/shop", mock.Anything).RunAndReturn(func(_ context.Context, _, _, sha string) (reaction.Commit, error) {
		return reaction.Commit{SHA: sha, At: utc.Now()}, nil
	}).Maybe()
	// The fix was made after the commit of the back.
	m.commits.EXPECT().Contains(mock.Anything, "alice", "acme/shop", mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _, _, head, sha string) (bool, error) {
		return head == "" || head == sha || head == fixSHA, nil
	}).Maybe()
	m.prHeads.EXPECT().Head(mock.Anything, mock.Anything, "acme/shop", mock.Anything).RunAndReturn(func(context.Context, string, string, int) (deliverymodel.Live, error) {
		return w.record.PRs[0].Live(), nil
	}).Maybe()
	m.liveHeads.EXPECT().Read(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
}

func (w *dispatchWorld) expectProject(m *dispatchMocks) {
	project := w.task.ProjectID
	m.deliveries.EXPECT().Find(mock.Anything, w.task.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*deliverymodel.Delivery, error) {
		return &w.record, nil
	}).Maybe()
	m.settings.EXPECT().ReviewEvery(mock.Anything, project).Return(w.every, nil).Maybe()
	m.settings.EXPECT().Repos(mock.Anything, project).Return([]string{"acme/shop"}, nil).Maybe()
	m.tiers.EXPECT().Reactions(mock.Anything, mock.Anything).Return(nil, false, nil).Maybe()
	m.budget.EXPECT().MayReview(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id bson.ObjectID) error {
		w.budgets = append(w.budgets, id)
		return nil
	}).Maybe()
	m.authors.EXPECT().Authors(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *reaction.Record) (reaction.Authors, error) {
		return reaction.Authors{Main: []string{w.author}}, nil
	}).Maybe()
	m.worked.EXPECT().CodexWorked(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	m.machines.EXPECT().FindActive(mock.Anything).RunAndReturn(func(context.Context) ([]*model.Runner, error) {
		now := utc.Now()
		return []*model.Runner{{ID: bson.NewObjectID(), LastSeenAt: &now, Status: model.Status{Pipelines: []string{model.SessionPipeline, model.ClaudeCommits, model.CodexPipeline, model.CodexCommits}}}}, nil
	}).Maybe()
	m.sessions.EXPECT().Pick(mock.Anything, mock.Anything).Return("", nil).Maybe()
	m.sessions.EXPECT().Ask(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return("", nil).Maybe()
	m.sessions.EXPECT().Drop(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	m.room.EXPECT().Request(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	m.said.EXPECT().Reserve(mock.Anything, mock.Anything, mock.Anything).Return(true, nil).Maybe()
	m.said.EXPECT().Release(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	m.owner.EXPECT().ReviewMissing(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
}
