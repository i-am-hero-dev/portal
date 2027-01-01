package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

var errBroken = errors.New("connection reset")

// brokenMem stores the write number at and loses its answer; the request is over then. refuse: it
// stores nothing. unread: no read works after it. late: a question whose settling no read finds,
// unless other stores it first, changed as somebody else's write would be.
type brokenMem struct {
	*questionMem
	at, writes     int
	refuse, unread bool
	leave          func()
	late           string
	other          func(q *model.Question)
}

func (m *brokenMem) write(do func() error) error {
	if m.writes++; m.writes != m.at {
		return do()
	}
	if m.refuse {
		return errx.Conflict("changed meanwhile")
	}
	if err := do(); err != nil {
		return err
	}
	m.leave()
	return errBroken
}

func (m *brokenMem) SetScenarios(ctx context.Context, id bson.ObjectID, prevRev int, list []model.Scenario, seq int, log []model.ScenarioChange) error {
	return m.write(func() error { return m.questionMem.SetScenarios(ctx, id, prevRev, list, seq, log) })
}

func (m *brokenMem) AddQuestions(ctx context.Context, id bson.ObjectID, prevSeq int, qs []model.Question, seq int, w *model.ScenarioWrite) error {
	return m.write(func() error { return m.questionMem.AddQuestions(ctx, id, prevSeq, qs, seq, w) })
}

func (m *brokenMem) AnswerQuestion(ctx context.Context, id bson.ObjectID, qid, answer, with string, at time.Time, w *model.ScenarioWrite) error {
	return m.write(func() error { return m.questionMem.AnswerQuestion(ctx, id, qid, answer, with, at, w) })
}

func (m *brokenMem) SettleQuestion(ctx context.Context, id bson.ObjectID, qid string, a *model.SettledAnswer, with string, at time.Time, w *model.ScenarioWrite) error {
	if qid == m.late {
		if m.other != nil {
			if err := m.questionMem.SettleQuestion(ctx, id, qid, a, with, at, w); err != nil {
				return err
			}
			m.other(findQuestion(m.t, qid))
		}
		return errBroken
	}
	return m.write(func() error { return m.questionMem.SettleQuestion(ctx, id, qid, a, with, at, w) })
}

func (m *brokenMem) FindByID(ctx context.Context, id bson.ObjectID) (*model.Task, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if m.unread && m.writes > 0 {
		return nil, errBroken
	}
	return m.questionMem.FindByID(ctx, id)
}

// contentCalls counts what follows a changed text.
type contentCalls int

func (c *contentCalls) OnContentChanged(context.Context, *model.Task) error { *c++; return nil }

// scenarioWrites are the writes that move the revision of the scenarios.
var scenarioWrites = map[string]func(ctx context.Context, svc *TaskService, id string) error{
	"the list": func(ctx context.Context, svc *TaskService, id string) error {
		_, err := svc.SetScenarios(ctx, id, []task.ScenarioInput{{Text: scenA}})
		return err
	},
	"a question with its answer": func(ctx context.Context, svc *TaskService, id string) error {
		_, _, err := svc.AskQuestions(ctx, id, []task.QuestionInput{{Text: "Size?", Answer: "Big"}})
		return err
	},
	"an answer": func(ctx context.Context, svc *TaskService, id string) error {
		_, _, err := svc.AnswerQuestion(ctx, id, "Q1", "Green", false)
		return err
	},
	"an answer that an agent records": func(ctx context.Context, svc *TaskService, id string) error {
		_, err := svc.SettleQuestions(ctx, id, []task.QuestionSettled{{QuestionID: "Q1", Answer: "Red"}})
		return err
	},
}

// toldWorld is a task with two open questions. leave ends the request.
func toldWorld(t *testing.T, mem *brokenMem) (svc *TaskService, ctx context.Context, p *toldPublisher) {
	t.Helper()
	svc, mem.questionMem, _ = decidedFixture(t, openQ("Q1", ""), openQ("Q2", ""))
	ctx, mem.leave = context.WithCancel(testCtx())
	t.Cleanup(mem.leave)
	p = &toldPublisher{rev: func() int { return mem.t.ScenarioRev }}
	svc.storage, svc.publisher = mem, p
	return svc, ctx, p
}

func TestTold_TheAnswerOfTheWriteIsLost(t *testing.T) {
	for name, write := range scenarioWrites {
		t.Run(name, func(t *testing.T) {
			mem := &brokenMem{at: 1}
			svc, ctx, p := toldWorld(t, mem)
			var followed contentCalls
			svc.contentHook = &followed
			require.ErrorIs(t, write(ctx, svc, mem.t.ID.Hex()), errBroken)
			require.Equal(t, []int{1}, p.told, "once, when it is stored")
			if name == "the list" {
				require.EqualValues(t, 1, followed, "a retry finds nothing changed")
			}
		})
	}
}

func TestTold_ARefusedWriteIsNot(t *testing.T) {
	for name, write := range scenarioWrites {
		t.Run(name, func(t *testing.T) {
			for _, unread := range []bool{false, true} { // also when the read for another try fails
				mem := &brokenMem{at: 1, refuse: true, unread: unread}
				svc, ctx, p := toldWorld(t, mem)
				agents := &recWatcher{}
				svc.watcher = agents
				require.Equal(t, errx.KindConflict, kindOf(t, write(ctx, svc, mem.t.ID.Hex())))
				require.Empty(t, p.told)
				require.Empty(t, agents.got)
			}
		})
	}
}

func TestTold_TheReadAfterTheWriteFails(t *testing.T) {
	for name, write := range scenarioWrites {
		t.Run(name, func(t *testing.T) {
			mem := &brokenMem{unread: true}
			svc, ctx, p := toldWorld(t, mem)
			err := write(ctx, svc, mem.t.ID.Hex())
			require.ErrorIs(t, err, errBroken)
			if name == "an answer that an agent records" {
				require.ErrorContains(t, err, "1 of 1 answers are stored, up to Q1: ")
			}
			require.Equal(t, []int{1}, p.told)
		})
	}
}

// The first answer is stored and the answer of the second write is lost: one event for both,
// and the agents hear of both, since a second try is refused.
func TestTold_ALaterAnswerIsLost(t *testing.T) {
	for name, write := range map[string]func(ctx context.Context, svc *TaskService, id string) error{
		"the owner": func(ctx context.Context, svc *TaskService, id string) error {
			_, _, err := svc.AnswerQuestions(ctx, id, []task.QuestionAnswer{{QuestionID: "Q1", Accept: true}, {QuestionID: "Q2", Accept: true}})
			return err
		},
		"an agent": func(ctx context.Context, svc *TaskService, id string) error {
			_, err := svc.SettleQuestions(ctx, id, []task.QuestionSettled{{QuestionID: "Q1", Answer: "Red"}, {QuestionID: "Q2", Answer: "Red"}})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			mem := &brokenMem{at: 2}
			svc, ctx, p := toldWorld(t, mem)
			agents := &recWatcher{}
			svc.watcher = agents
			err := write(ctx, svc, mem.t.ID.Hex())
			require.ErrorIs(t, err, errBroken)
			if name == "an agent" {
				require.ErrorContains(t, err, "2 of 2 answers are stored, up to Q2: ")
				require.NotContains(t, err.Error(), "not known")
			}
			require.Equal(t, []int{2}, p.told)
			require.Len(t, agents.got, 1)
			require.Contains(t, agents.got[0].Text, "Q1 answered")
			require.Contains(t, agents.got[0].Text, "Q2 answered")

			mem = &brokenMem{at: 2, unread: true} // nobody can tell that the second one is stored
			svc, ctx, _ = toldWorld(t, mem)
			agents = &recWatcher{}
			svc.watcher = agents
			err = write(ctx, svc, mem.t.ID.Hex())
			require.ErrorIs(t, err, errBroken)
			if name == "an agent" {
				require.ErrorContains(t, err, "1 of 2 answers are stored, up to Q1: whether Q2 is stored is not known")
			}
			require.Len(t, agents.got, 1)
			require.NotContains(t, agents.got[0].Text, "Q2")
		})
	}
}
