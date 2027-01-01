package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/mcpserver"
	roommocks "iamhero.dev/internal/room/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// askingTasks is the task service of DEMO-1, which also stores questions.
type askingTasks struct {
	*taskmocks.Service
	*taskmocks.QuestionDesk
}

// ownSessions is the projectRig with session ids long enough to mention: the calls come
// from the claude process "7-100", which runs film.
type ownSessions struct {
	*projectRig
	tasks *askingTasks
	asked []task.QuestionInput
	room  *mcpserver.RoomsSeen
	// joined are the joins that were stored, as "room|session"; listening is the one that
	// joined or spoke in a room before.
	joined    []string
	listening string
}

func ownRig(t *testing.T) *ownSessions {
	o := &ownSessions{
		projectRig: newProjectRig(t, "aaaaaaaa-demo", "", "bbbbbbbb-film", "cccccccc-other", "", "dddddddd-none"),
		room:       &mcpserver.RoomsSeen{},
	}
	o.rows[2].MCPCallers, o.rows[3].MCPCallers = []string{"tok#7-90-5", "tok#7-100-5"}, []string{"tok#7-200-5"}
	o.rows[2].TokenID, o.rows[3].TokenID = "tok", "tok"
	desk := taskmocks.NewQuestionDesk(t)
	desk.EXPECT().AskQuestions(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ string, in []task.QuestionInput) (*taskmodel.Task, []taskmodel.Question, error) {
			o.asked = append(o.asked, in...)
			return o.task, []taskmodel.Question{{ID: "Q1"}}, nil
		}).Maybe()
	tasks := taskmocks.NewService(t)
	tasks.EXPECT().GetByKey(mock.Anything, o.task.Key).Return(o.task, nil).Maybe()
	tasks.EXPECT().GetByKey(mock.Anything, mock.Anything).Return(nil, errx.NotFound("task not found")).Maybe()
	tasks.EXPECT().GetByID(mock.Anything, mock.Anything).Return(o.task, nil).Maybe()
	o.tasks = &askingTasks{tasks, desk}
	o.cfg.Tasks, o.cfg.Rooms = o.tasks, o.rooms(t)
	o.s = mcpserver.Bare(&o.cfg)
	return o
}

// rooms stores the joins and says who listens; it reads and takes lines as RoomsOf does.
func (o *ownSessions) rooms(t *testing.T) *roommocks.Service {
	m := mcpserver.RoomsOf(t, o.room)
	m.EXPECT().Join(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, name, session string) error {
		o.joined = append(o.joined, name+"|"+session)
		return nil
	}).Maybe()
	m.EXPECT().Listens(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, name, session string) (bool, error) {
		return o.listening == name+"|"+session, nil
	}).Maybe()
	return m
}
