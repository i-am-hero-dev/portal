package wire

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/epicqa/filing"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/service"
	"iamhero.dev/internal/epicqa/storage"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// Creator is the task service: it numbers a task and sends its events.
type Creator interface {
	Create(ctx context.Context, in *task.CreateInput) (*taskmodel.Task, error)
	QuestionsChanged(ctx context.Context, t *taskmodel.Task)
	MarkQARound(ctx context.Context, epicID, round bson.ObjectID, judge tasksvc.QAJudge) (*taskmodel.Task, error)
	ReopenForQA(ctx context.Context, id, round bson.ObjectID, moves int) (*taskmodel.Task, error)
	AuditQAReopen(ctx context.Context, t *taskmodel.Task)
	PublishQAReopen(ctx context.Context, t *taskmodel.Task) error
	NotifyQAReopen(ctx context.Context, t *taskmodel.Task)
	ReopenDoneParent(ctx context.Context, child *taskmodel.Task) error
}

// GapStore is what filing reads and writes in the task storage.
type GapStore interface {
	AddGapQuestion(ctx context.Context, epicID bson.ObjectID, prev int, q *taskmodel.Question) (bool, error)
	FindByIDWithDeleted(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	FindByFinding(ctx context.Context, key string) (*taskmodel.Task, error)
}

// filingTasks creates through the service and finds in storage.
type filingTasks struct {
	Creator
	GapStore
	log *zap.Logger
}

// AddGapQuestion is the storage's conditional write; a question that was added is announced
// as the service announces one. A failed read for that loses only the event: the question
// is stored, and the page shows it at its next load.
func (t filingTasks) AddGapQuestion(ctx context.Context, epicID bson.ObjectID, prev int, q *taskmodel.Question) (bool, error) {
	ok, err := t.GapStore.AddGapQuestion(ctx, epicID, prev, q)
	if !ok || err != nil {
		return ok, err
	}
	epic, rerr := t.FindByIDWithDeleted(ctx, epicID)
	if rerr != nil {
		logctx.L(ctx, t.log).Warn("the epic of a new gap question could not be read for its event", zap.String("epicID", epicID.Hex()), zap.Error(rerr))
		return true, nil
	}
	t.QuestionsChanged(ctx, epic)
	return true, nil
}

// MarkWriter is the task service's MarkQARound.
type MarkWriter func(ctx context.Context, epicID, roundID bson.ObjectID, judge tasksvc.QAJudge) (*taskmodel.Task, error)

// QAMarks marks the epics of found rounds, for the hub and the filing.
func QAMarks(ses *mg.Session, write MarkWriter, log *zap.Logger) *service.Marks {
	store, tasks := storage.New(ses), taskstore.NewMongoStorage(ses, log)
	return &service.Marks{
		Gate: &service.Gate{Records: store, Tasks: tasks}, Done: store.Marked, Round: store.ByID,
		Changed: Results(ses, log).ChangedForFiling,
		Write: func(ctx context.Context, epicID, roundID bson.ObjectID, judge tasksvc.QAJudge) error {
			_, err := write(ctx, epicID, roundID, judge)
			return err
		},
	}
}

// HubResults takes what walkers post in the hub: a finding marks its epic right away, and
// file starts the filing.
func HubResults(ses *mg.Session, write MarkWriter, file func(context.Context, string, bson.ObjectID) error, log *zap.Logger) *service.Results {
	results := Results(ses, log)
	marks := QAMarks(ses, write, log)
	results.File, results.Mark = file, func(ctx context.Context, r *model.Round) error {
		_, err := marks.Mark(ctx, r) // what stays owed, the filing does
		return err
	}
	return results
}

// Filer files the findings of rounds; base is the hub's address.
func Filer(ses *mg.Session, tasks Creator, comments filing.Comments, base string, log *zap.Logger) *filing.Filer {
	return &filing.Filer{
		Rounds: storage.New(ses), Tasks: filingTasks{tasks, taskstore.NewMongoStorage(ses, log), log}, Comments: comments,
		Changed: Results(ses, log).ChangedForFiling, BaseURL: base, Now: utc.Now, Log: log,
		Mark: QAMarks(ses, tasks.MarkQARound, log).Mark,
	}
}
