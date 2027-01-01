package handlers_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
)

func TestTaskRow_ApproveSaysWhatItAccepts(t *testing.T) {
	const wide = "and the earlier commits of DEMO-1 that it is built on?"
	const task, alone = `name="covers" value="task"`, `name="covers" value="commit"`
	r, path := newTaskRig()
	s := &r.st.Standings[1]
	_, html := r.do(t, "GET", path, nil)
	assert.Contains(t, html, wide)
	assert.Contains(t, html, task)

	s.Block, s.Alone = &release.Block{Reason: release.ReasonNoTask, Alone: true}, true
	_, html = r.do(t, "GET", path, nil)
	assert.NotContains(t, html, wide, "a commit without a task is approved alone")
	assert.Contains(t, html, alone)
	assert.NotContains(t, html, task)
	assert.Contains(t, html, `value="approval"`)

	// Sent back after its approval: the old one does not help, a new one does.
	s.Alone = false
	s.Block, s.Approval = &release.Block{Reason: release.ReasonBack}, r.st.Standings[0].Approval
	_, html = r.do(t, "GET", path, nil)
	assert.Contains(t, html, wide)
	assert.Contains(t, html, `aria-label="Approve again bbbbbbbb"`)
	assert.NotContains(t, html, "covers the earlier ones", "one commit is held")

	// Several are held: the row says that one press is enough, and withdrawing
	// such an approval says what it takes back.
	mark := *s.Approval
	mark.TaskKey = "DEMO-1"
	r.st.Line.Commits[1].Parents = []string{r.st.Line.Commits[0].SHA}
	r.st.Standings[0].MayShip, r.st.Standings[0].Block, r.st.Standings[0].Approval = false, s.Block, &mark
	_, html = r.do(t, "GET", path, nil)
	assert.Contains(t, html, "Approve again at bbbbbbbb covers the earlier ones of DEMO-1 too.")
	assert.Contains(t, html, "The earlier commits of DEMO-1 that it is built on lose it too.")

	// With another approval of the same commit it does not need a review again.
	assert.Contains(t, html, "It then needs a review again.")
	other := mark
	other.ID, other.TaskKey = bson.NewObjectID(), ""
	r.st.Marks = append(r.st.Marks, other)
	_, html = r.do(t, "GET", path, nil)
	assert.Contains(t, html, "Another approval of this commit stays. The earlier commits of DEMO-1")
	r.st.Marks[len(r.st.Marks)-1].RunGate = true // of a run: it ends with the owner's
	_, html = r.do(t, "GET", path, nil)
	assert.NotContains(t, html, "Another approval of this commit stays.")
	r.st.Marks = nil

	// The other one came in from another branch: no promise about it.
	r.st.Line.Commits[1].Parents = nil
	_, html = r.do(t, "GET", path, nil)
	assert.Contains(t, html, "Approve again at bbbbbbbb covers only the commits of DEMO-1 that it is built on.")
	assert.NotContains(t, html, "covers the earlier ones")

	// The newest is approved alone, which leaves the earlier one held: the wider
	// approval is offered there.
	r.st.Line.Commits[1].Parents = []string{r.st.Line.Commits[0].SHA}
	held := s.Block
	s.Block, s.Frees = nil, []release.Freed{{TaskKey: "DEMO-1"}}
	_, html = r.do(t, "GET", path, nil)
	assert.Contains(t, html, `aria-label="Approve earlier work too bbbbbbbb"`)
	assert.Contains(t, html, "bbbbbbbb is approved already. Also approve the earlier commits of DEMO-1")
	assert.NotContains(t, html, "covers the earlier ones", "the button says it")
	assert.NotContains(t, html, "will still wait")
	s.Frees[0].After = &model.Commit{SHA: strings.Repeat("f", 40), Keys: []string{"DEMO-3"}}
	_, html = r.do(t, "GET", path, nil)
	assert.Contains(t, html, "bbbbbbbb will still wait for ffffffff, which this does not approve.")
	s.Frees = []release.Freed{{TaskKey: "DEMO-2"}}
	_, html = r.do(t, "GET", path, nil)
	assert.NotContains(t, html, "Approve earlier work too", "work of another task")
	s.Block, s.Frees = held, nil

	// A question may name a commit of another task: it is approved alone.
	// Also when a review of DEMO-1 sent it back.
	r.st.Standings[1].Tasks, r.st.Standings[1].Own = []string{"DEMO-2", "DEMO-1"}, []string{"DEMO-2"}
	_, html = r.do(t, "GET", path+"?q=Q1", nil)
	assert.NotContains(t, html, wide)
	assert.Contains(t, html, "Approve bbbbbbbb alone?")
	assert.Contains(t, html, alone)
}
