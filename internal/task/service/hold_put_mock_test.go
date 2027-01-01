package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// Only a hold that says what it waits for, and that something can end, is taken.
func TestPutOnHold_ByHand(t *testing.T) {
	open := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-2", Status: model.StatusTodo}
	done := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-3", Status: model.StatusDone}
	self := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: model.StatusTodo}
	x, y := "x", "y"
	for name, c := range map[string]struct {
		status string
		in     task.UpdateInput
		refuse error
		words  string
	}{
		"nothing said":          {in: task.UpdateInput{Hold: &task.HoldInput{}}, refuse: task.ErrHoldText},
		"a window without end":  {in: task.UpdateInput{Hold: &task.HoldInput{Kind: model.HeldWindow, Text: "a day of logs"}}, refuse: task.ErrHoldUntil},
		"a window that is over": {in: task.UpdateInput{Hold: &task.HoldInput{Kind: model.HeldWindow, Text: "a day of logs", Until: "2020-01-01"}}, refuse: task.ErrHoldUntil},
		"a window":              {in: task.UpdateInput{Hold: &task.HoldInput{Kind: model.HeldWindow, Text: "a day of logs", Until: "2099-01-01"}}, words: "a day of logs, until 2099-01-01 00:00 UTC"},
		"a deploy of a branch":  {in: task.UpdateInput{Hold: &task.HoldInput{Kind: model.HeldDeploy, Ref: "main"}}, refuse: task.ErrHoldCommit},
		"a deploy":              {in: task.UpdateInput{Hold: &task.HoldInput{Kind: model.HeldDeploy, Ref: "ABCDEF0"}}, words: "the deploy of abcdef0"},
		"itself":                {in: task.UpdateInput{Hold: &task.HoldInput{Kind: model.HeldTask, Ref: "DEMO-1"}}, refuse: task.ErrHoldTask},
		"a closed task":         {in: task.UpdateInput{Hold: &task.HoldInput{Kind: model.HeldTask, Ref: "DEMO-3"}}, refuse: task.ErrHoldTask},
		"an unseen task":        {in: task.UpdateInput{Hold: &task.HoldInput{Kind: model.HeldTask, Ref: "HOME-1"}}, refuse: task.ErrHoldTask},
		"an open task":          {in: task.UpdateInput{Hold: &task.HoldInput{Kind: model.HeldTask, Ref: "demo-2"}}, words: "DEMO-2"},
		"a question":            {in: task.UpdateInput{Hold: &task.HoldInput{Kind: model.HeldQuestion, Ref: "Q1"}}, refuse: task.ErrHoldKind},
		"a hold and a lift":     {in: task.UpdateInput{Hold: &task.HoldInput{Text: x}, LiftHold: &y}, refuse: task.ErrHoldBoth},
		"on a closed task":      {status: model.StatusCancelled, in: task.UpdateInput{Hold: &task.HoldInput{Text: x}}, refuse: task.ErrHoldClosed},
		"a lift without a line": {in: task.UpdateInput{LiftHold: new(string)}, refuse: task.ErrLiftLine},
		"nothing to lift":       {in: task.UpdateInput{LiftHold: &x}, refuse: task.ErrLiftNotHeld},
	} {
		t.Run(name, func(t *testing.T) {
			st := mocks.NewStorage(t)
			for _, o := range []*model.Task{open, done, self} {
				st.EXPECT().FindByKey(mock.Anything, o.Key).Return(o, nil).Maybe()
			}
			st.EXPECT().FindByKey(mock.Anything, "HOME-1").Return(nil, task.ErrTaskNotFound).Maybe()
			tk := *self
			if c.status != "" {
				tk.Status = c.status
			}
			err := (&TaskService{storage: st}).applyHold(testCtx(), &tk, &c.in, "")
			if c.refuse != nil {
				require.ErrorIs(t, err, c.refuse)
				assert.Nil(t, tk.HeldBy)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, tk.HeldBy)
			assert.Equal(t, c.words, tk.HeldBy.Words())
		})
	}
}

// A lift passes what stands now, so only a new reason holds the task again; a task that is
// closed by the same update drops the hold put on by hand.
func TestLiftHold_PassesWhatStands(t *testing.T) {
	other := bson.NewObjectID()
	reasons := []model.HeldReason{
		{Kind: model.HeldQuestion, Ref: "Q1"},
		{Kind: model.HeldTask, Ref: "DEMO-2", TaskID: other},
		{Kind: model.HeldDeploy, Ref: "abcdef0"},
		{Kind: model.HeldWindow, Ref: "review-1"},
		{Kind: model.HeldWindow, Text: "by hand"},
		{Kind: model.HeldOther, Text: "a part"},
	}
	tk := &model.Task{ID: bson.NewObjectID(), Status: model.StatusTodo, HeldBy: &model.HeldReason{Kind: model.HeldOther, Text: "a part"}}
	holds := mocks.NewHolds(t)
	holds.EXPECT().Holds(mock.Anything, []*model.Task{tk}).Return(map[bson.ObjectID]*task.Held{tk.ID: {Reasons: reasons}}, nil).Once()
	line := " works around DEMO-2\nby reading the old file "

	require.NoError(t, (&TaskService{holds: holds}).applyHold(testCtx(), tk, &task.UpdateInput{LiftHold: &line}, ""))
	assert.Nil(t, tk.HeldBy)
	assert.Equal(t, []string{"owner_question:Q1", "task:" + other.Hex(), "deploy:abcdef0", "prod_window:review-1"}, tk.HeldPassed)
	require.Len(t, tk.HeldLog, 1)
	assert.True(t, tk.HeldLog[0].Lifted)
	assert.Equal(t, "works around DEMO-2 by reading the old file", tk.HeldLog[0].Text)

	tk.HeldBy, tk.Status = &model.HeldReason{Kind: model.HeldOther, Text: "a part"}, model.StatusCancelled
	require.NoError(t, (&TaskService{}).applyHold(testCtx(), tk, &task.UpdateInput{}, ""))
	assert.Nil(t, tk.HeldBy)
}

// decisionHolds is what a task waits for, with what models said about its decisions.
type (
	holdsMock     = mocks.Holds
	decisionsMock = mocks.Decisions
)

type decisionHolds struct {
	*holdsMock
	*decisionsMock
}

// A person's plain hold is tied to the open decision or question; an agent names what it waits for.
func TestPutOnHold_TiedToADecision(t *testing.T) {
	const claude, codex = "tok#7-100-5", "tok#codex-1"
	start := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	say := func(minute int, author, body string) *model.Comment {
		return &model.Comment{ID: bson.NewObjectID(), Type: model.CommentDecision, AuthorType: string(actor.TypeAgent), AuthorID: author, Body: body, CreatedAt: start.Add(time.Duration(minute) * time.Minute)}
	}
	proposal, agrees := say(1, claude, "A or B? I recommend A."), say(3, codex, "Agree with A.")
	counter := say(3, codex, "No, B, because it is cheaper.")
	prompt := say(1, model.ReviewLimitAuthor, "Accept it?")
	newer, earlier := say(61, claude, "Wood or steel?"), say(0, codex, "A or B?")
	question := []model.Question{{ID: "Q1", Text: "Blue?", AskedAt: start.Add(2 * time.Minute)}}
	plain, other := task.HoldInput{Text: "A or B"}, task.HoldInput{Kind: model.HeldOther, Text: "A or B"}
	on := func(ref string) task.HoldInput { return task.HoldInput{Kind: model.HeldDecision, Ref: ref} }

	for name, c := range map[string]struct {
		session   string
		said      []*model.Comment
		questions []model.Question
		in        task.HoldInput
		refused   bool
		kind, ref string
	}{
		"its own proposal":                {said: []*model.Comment{proposal}, in: plain, kind: model.HeldDecision, ref: proposal.ID.Hex()},
		"a counterproposal":               {said: []*model.Comment{proposal, counter}, in: plain, kind: model.HeldDecision, ref: counter.ID.Hex()},
		"nothing is open":                 {said: []*model.Comment{proposal, agrees}, in: plain, kind: model.HeldOther},
		"a newer question":                {said: []*model.Comment{proposal}, questions: question, in: plain, kind: model.HeldDecision, ref: "Q1"},
		"a newer decision":                {said: []*model.Comment{newer}, questions: question, in: plain, kind: model.HeldDecision, ref: newer.ID.Hex()},
		"a date keeps the hold plain":     {said: []*model.Comment{proposal}, in: task.HoldInput{Text: "the shop", Until: "2099-01-01"}, kind: model.HeldOther},
		"the prompt is not a question":    {said: []*model.Comment{prompt}, in: plain, kind: model.HeldOther},
		"a proposal before the prompt":    {said: []*model.Comment{earlier, prompt}, in: plain, kind: model.HeldDecision, ref: earlier.ID.Hex()},
		"an agent's other":                {session: claude, said: []*model.Comment{proposal}, questions: question, in: other, kind: model.HeldOther},
		"a prompt with the owner":         {session: claude, said: []*model.Comment{prompt}, questions: []model.Question{{ID: "Q1", Text: "A?", Positions: []model.Position{{CommentID: prompt.ID.Hex()}}}}, in: on(prompt.ID.Hex()), refused: true},
		"the decision it names":           {session: claude, said: []*model.Comment{proposal}, in: on(proposal.ID.Hex()), kind: model.HeldDecision, ref: proposal.ID.Hex()},
		"the question it names":           {session: claude, questions: question, in: on("Q1"), kind: model.HeldDecision, ref: "Q1"},
		"no ref":                          {session: claude, said: []*model.Comment{proposal}, in: on(""), refused: true},
		"a part of the id":                {session: claude, said: []*model.Comment{proposal}, in: on(proposal.ID.Hex()[:8]), refused: true},
		"no such comment":                 {session: claude, said: []*model.Comment{proposal}, in: on(bson.NewObjectID().Hex()), refused: true},
		"no such question":                {session: claude, said: []*model.Comment{proposal}, in: on("Q1"), refused: true},
		"the reply that agrees":           {session: claude, said: []*model.Comment{proposal, agrees}, in: on(agrees.ID.Hex()), refused: true},
		"a decision that is answered":     {session: claude, said: []*model.Comment{proposal, agrees}, in: on(proposal.ID.Hex()), refused: true},
		"a prompt that has its answer":    {session: codex, said: []*model.Comment{prompt, say(2, codex, "Agree, accept it")}, in: on(prompt.ID.Hex()), refused: true},
		"a prompt that waits for another": {session: codex, said: []*model.Comment{prompt}, in: on(prompt.ID.Hex()), kind: model.HeldDecision, ref: prompt.ID.Hex()},
	} {
		t.Run(name, func(t *testing.T) {
			tk := &model.Task{ID: bson.NewObjectID(), Status: model.StatusTodo, Questions: c.questions}
			holds := decisionHolds{mocks.NewHolds(t), mocks.NewDecisions(t)}
			holds.decisionsMock.EXPECT().Decisions(mock.Anything, []bson.ObjectID{tk.ID}).Return(map[bson.ObjectID][]*model.Comment{tk.ID: c.said}, nil).Maybe()
			ctx := testCtx() // a person
			if c.session != "" {
				ctx = actor.Set(ctx, actor.Actor{Type: actor.TypeAgent, ID: c.session, Name: "agent"})
			}

			err := (&TaskService{holds: holds}).applyHold(ctx, tk, &task.UpdateInput{Hold: &c.in}, "")
			if c.refused {
				require.ErrorIs(t, err, task.ErrHoldDecision)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.kind, tk.HeldBy.Kind)
			assert.Equal(t, c.ref, tk.HeldBy.Ref)
		})
	}
}
