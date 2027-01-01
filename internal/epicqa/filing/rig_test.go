package filing_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/filing"
	"iamhero.dev/internal/epicqa/filing/mocks"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/service"
	servicemocks "iamhero.dev/internal/epicqa/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

const sha = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"

// rig is an epic with one subtask and a Filer over mocks. The answer to "did the epic
// change" is the real one, over mocked reads.
type rig struct {
	t        *testing.T
	rounds   *mocks.Rounds
	tasks    *mocks.Tasks
	epics    *servicemocks.EpicTasks
	comments *servicemocks.EpicComments
	merged   *servicemocks.Merged
	notes    *mocks.Comments
	filer    *filing.Filer
	now      time.Time
	epic     *taskmodel.Task
	child    *taskmodel.Task
	numbers  int // the last task number given
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, rounds: mocks.NewRounds(t), tasks: mocks.NewTasks(t), epics: servicemocks.NewEpicTasks(t),
		comments: servicemocks.NewEpicComments(t), merged: servicemocks.NewMerged(t), notes: mocks.NewComments(t), now: utc.Now()}
	r.epic = &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "DEMO-1", Title: "Price list",
		Description: "People keep a price list.", Status: taskmodel.StatusTodo}
	r.numbers = 1 // the epic
	r.child = r.subtask("", taskmodel.StatusInProgress, 1)
	results := &service.Results{Epics: service.Epics{Tasks: r.epics, Comments: r.comments}, Merged: r.merged, Now: utc.Now}
	r.filer = &filing.Filer{Rounds: r.rounds, Tasks: r.tasks, Comments: r.notes, Changed: results.ChangedForFiling,
		BaseURL: "https://hub.example", Now: func() time.Time { return r.now }}
	return r
}

// subtask is a task with the next number, so no two have the same.
func (r *rig) subtask(finding, status string, moves int) *taskmodel.Task {
	r.numbers++
	n := r.numbers
	return &taskmodel.Task{ID: bson.NewObjectID(), Key: fmt.Sprintf("DEMO-%d", n), Title: "Sub", Finding: finding,
		Status: status, StatusHistory: make([]taskmodel.StatusChange, moves)}
}

func finding(kind, issue string) model.Finding {
	f := model.Finding{Kind: kind, Role: "owner", Step: "opened the list", Item: "S1", Issue: issue, What: "the list was empty", Evidence: "GET /prices 200, 0 rows", Caught: "no"}
	if kind == model.KindGap {
		f.Question, f.Proposal = "May a member edit a price?", "No, only the owner."
	}
	f.Key = fmt.Sprintf("DEMO-1/%s/%s/%s", kind, f.Item, issue)
	return f
}

// round is a round of the epic that ended with the findings, its records as the end makes them.
func (r *rig) round(state string, found ...model.Finding) *model.Round {
	return &model.Round{ID: bson.NewObjectID(), ProjectID: r.epic.ProjectID, EpicID: r.epic.ID, EpicKey: r.epic.Key, Number: 1,
		State: state, Contract: model.Freeze(r.epic, nil, []*taskmodel.Task{r.child}), Repo: "acme/shop", SHA: sha,
		Findings: found, Filings: model.FilingsOf(state, found)}
}

// moved is the round as a later read shows it: the records of the keys do not wait.
func moved(rd *model.Round, keys ...string) *model.Round {
	out := *rd
	out.Filings = append([]model.Filing(nil), rd.Filings...)
	for _, key := range keys {
		for i := range out.Filings {
			if out.Filings[i].Key == key {
				out.Filings[i].State = model.FilingFiled
			}
		}
	}
	return &out
}

// reads expects the next read of the round.
func (r *rig) reads(rd *model.Round) *mock.Call {
	return r.rounds.EXPECT().ByID(mock.Anything, rd.ID).Return(rd, nil).Once()
}

// linkStarts expects what every Link does before it looks at a record.
func (r *rig) linkStarts(rd *model.Round) {
	r.reads(rd)
	r.rounds.EXPECT().Tried(mock.Anything, rd.ID, r.now).Return(nil).Once()
	r.epicIs(r.epic)
}

func (r *rig) epicIs(epic *taskmodel.Task) *mock.Call {
	return r.tasks.EXPECT().FindByIDWithDeleted(mock.Anything, r.epic.ID).Return(epic, nil).Once()
}

// file runs the workflow's steps once, as FileWorkflow does.
func (r *rig) file(id bson.ObjectID) (filing.Step, error) {
	step, err := r.filer.Link(r.t.Context(), id)
	for err == nil && step.Pending > 0 && step.Changed == "" {
		step, err = r.filer.Write(r.t.Context(), id)
	}
	return step, err
}
