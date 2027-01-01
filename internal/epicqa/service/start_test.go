package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/service"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

func TestStart_TwoAtOnce(t *testing.T) {
	d := newDesk(t)
	other := d.walking()
	d.addLosesTo(other)
	for range 2 {
		d.hasRun(other, true)
		d.queues("", nil)
		assert.Equal(t, other.ID, d.start().ID)
	}
	assert.Equal(t, []bson.ObjectID{other.RunID, other.RunID}, d.runs, "never a run of the round that lost")
}

func TestStart_TheRunWasNotQueued(t *testing.T) {
	d := newDesk(t)
	kept := d.adds()
	d.queues("", errDown)
	_, err := d.rounds.Start(d.ctx, &service.Ask{EpicID: d.epic.ID, Person: "alice"})
	require.ErrorIs(t, err, errDown)
	d.holds(kept, nil)
	d.hasRun(kept, false)
	d.queues("", nil)
	r := d.start()
	assert.Equal(t, 1, r.Number, "the round that is there")
	assert.Equal(t, []bson.ObjectID{r.RunID, r.RunID}, d.runs)
}

// The round waited for its run, and meanwhile the epic is another.
func TestStart_ChangedBeforeTheRunWasQueued(t *testing.T) {
	d := newDesk(t)
	old := d.walking()
	d.holds(old, nil)
	d.epic.Questions[0].Answer = "Everybody."
	d.merge(second)
	d.hasRun(old, false)
	wrote := d.ends(old, func() { d.holds(stale(old, "the contract or a subtask changed before the walk could start"), nil) })
	d.adds()
	d.queues("", nil)
	r := d.start()
	assert.Equal(t, 2, r.Number)
	assert.Equal(t, second, r.SHA)
	assert.Equal(t, model.StateStale, wrote.State)
	assert.Equal(t, []bson.ObjectID{r.RunID}, d.runs)
}

func TestStart_NothingNew(t *testing.T) {
	d := newDesk(t)
	passed := checked(d.walking(), model.StatePassed)
	d.holds(passed, passed)
	assert.Equal(t, passed.ID, d.start().ID)
	d.merge(second)
	d.adds()
	d.queues("", nil)
	assert.Equal(t, 2, d.start().Number)
}

func TestStart_NotRun(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*desk)
		want   string
	}{
		"every model had a part":      {func(d *desk) { d.models = append([]string{"gpt-6"}, reaction.Walkers...) }, "the owner has to name the reviewer"},
		"only Codex is left":          {func(d *desk) { d.models = reaction.Walkers }, "every model that can walk an app"},
		"an author nobody can name":   {func(d *desk) { d.unknown = reaction.ErrAuthorUnknown }, "cannot name every model"},
		"a role without an account":   {func(d *desk) { d.profile = "roles: [{name: owner, login: /demo}, {name: member}]" }, "the role member has no account"},
		"no profile":                  {func(d *desk) { d.profile = "" }, "no role has an account"},
		"no commit on main":           {func(d *desk) { d.landed[0].OnDefault = false }, "no commit of the epic"},
		"only commits of other repos": {func(d *desk) { d.landed[0].Repo = "acme/site" }, "no commit of the epic"},
		"a subtask is not done":       {func(d *desk) { d.subs[1].Status = taskmodel.StatusReview }, "DEMO-3 is not done"},
		"no subtasks": {func(d *desk) {
			d.subs[0].Status, d.subs[1].Status = taskmodel.StatusCancelled, taskmodel.StatusCancelled
		}, "no subtasks"},
		"no machine": {func(d *desk) { d.noOne = "no computer of yours" }, "no computer of yours"},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t)
			c.change(d)
			kept := d.adds()
			r := d.start()
			assert.Equal(t, model.StateNotRun, r.State)
			assert.Contains(t, r.Reason, c.want)
			assert.False(t, r.Checked(), "never a pass")
			assert.Empty(t, d.runs)
			assert.Equal(t, taskmodel.StatusReview, d.epic.Status, "the epic is not closed")
			assert.Equal(t, model.StateNotRun, kept.State)
			assert.NotNil(t, kept.EndedAt)
			d.holds(kept, nil)
			assert.Equal(t, r.ID, d.start().ID, "asked again for the same reason")
		})
	}
}

func TestStart_TheOwnerNamesTheWalker(t *testing.T) {
	d := newDesk(t)
	d.unknown = reaction.ErrAuthorUnknown
	kept := d.adds()
	require.Equal(t, model.StateNotRun, d.start().State)
	d.holds(kept, nil)
	d.adds()
	d.queues("", nil)
	r, err := d.rounds.Start(d.ctx, &service.Ask{EpicID: d.epic.ID, Person: "alice", Walker: "claude-fable-5-2"})
	require.NoError(t, err)
	assert.Equal(t, model.StateWalking, r.State)
	assert.Equal(t, "claude-fable-5-2", r.Walker)
	_, err = d.rounds.Start(d.ctx, &service.Ask{EpicID: d.epic.ID, Person: "alice", Walker: "codex"})
	require.Equal(t, 422, errx.HTTPStatus(err), "no runner walks with it")
}
