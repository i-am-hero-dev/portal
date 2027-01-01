package views

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// Whose claim was released is told by the newest claim of that holder before the release.
func TestReleasedOf_AHolderOfUnknownTypeKeepsTheStoredName(t *testing.T) {
	const taken = model.ClaimActionClaimed
	release := model.ClaimEvent{Action: model.ClaimActionReleased, ByID: "alice", ByType: "user", Holder: "you", HolderID: "bob"}
	with := func(change func(*model.ClaimEvent)) model.ClaimEvent {
		e := release
		change(&e)
		return e
	}
	bob := model.ClaimEvent{Action: taken, ByID: "bob", ByType: "user"}
	for name, c := range map[string]struct {
		log   []model.ClaimEvent // the release is the last one, or before the later claim
		at    int
		want  string
		other bool
	}{
		"a person":                     {[]model.ClaimEvent{bob, release}, 1, "bob", true},
		"an agent called you":          {[]model.ClaimEvent{{Action: taken, ByID: "bob", ByType: "agent", ByName: "you"}, release}, 1, "", true},
		"the claim is out of the log":  {[]model.ClaimEvent{release}, 0, "", true},
		"the claim has no type":        {[]model.ClaimEvent{{Action: taken, ByID: "bob"}, release}, 1, "", true},
		"the newest claim has no type": {[]model.ClaimEvent{bob, {Action: taken, ByID: "bob"}, release}, 2, "", true},
		"a later claim does not count": {[]model.ClaimEvent{release, bob}, 0, "", true},
		"a claim of somebody else":     {[]model.ClaimEvent{{Action: taken, ByID: "bob2", ByType: "user"}, release}, 1, "", true},
		"a release is no claim":        {[]model.ClaimEvent{{Action: model.ClaimActionReleased, ByID: "bob", ByType: "user"}, release}, 1, "", true},
		"a stored name":                {[]model.ClaimEvent{bob, with(func(e *model.ClaimEvent) { e.Holder = "laptop" })}, 1, "", true},
		"no id of the holder":          {[]model.ClaimEvent{bob, with(func(e *model.ClaimEvent) { e.HolderID, e.ByName = "", "Alice" })}, 1, "", true},
		"no id, both labels are you":   {[]model.ClaimEvent{bob, with(func(e *model.ClaimEvent) { e.HolderID = "" })}, 1, "", false},
		"the holder's own":             {[]model.ClaimEvent{bob, with(func(e *model.ClaimEvent) { e.ByID = "bob" })}, 1, "", false},
		"no holder at all":             {[]model.ClaimEvent{bob, with(func(e *model.ClaimEvent) { e.Holder = "" })}, 1, "", false},
		"a claim":                      {[]model.ClaimEvent{bob}, 0, "", false},
	} {
		of, other := releasedOf(c.log, c.at)
		assert.Equal(t, c.want, of, name)
		assert.Equal(t, c.other, other, name)
	}
}

// The claim that names a holder may be older than the events that the log shows.
func TestActivity_AHolderIsKnownFromAClaimThatIsNotShown(t *testing.T) {
	tk := &model.Task{ClaimLog: []model.ClaimEvent{{Action: model.ClaimActionClaimed, ByID: "bob", ByType: "user"}}}
	for range model.ShownClaimLog {
		tk.ClaimLog = append(tk.ClaimLog, model.ClaimEvent{Action: model.ClaimActionClaimed, ByID: "key", ByType: "agent", ByName: "planner"})
	}
	tk.ClaimLog = append(tk.ClaimLog, model.ClaimEvent{Action: model.ClaimActionReleased, ByID: "alice", ByType: "user", Holder: "you", HolderID: "bob"})

	assert.Equal(t, []string{"bob"}, Others("alice", ActivityPeople(tk, nil)))
	ev := appendStatusAndClaims(nil, tk, Reader{ID: "alice", Names: map[string]string{"bob": "Bob"}})
	assert.Len(t, ev, model.ShownClaimLog)
	last := ev[len(ev)-1]
	assert.Equal(t, "you", last.Source)
	assert.Equal(t, "released the claim of Bob", last.Text)
	assert.Equal(t, "you", tk.ClaimLog[len(tk.ClaimLog)-1].Holder, "the task is not changed")
}

func TestStatusLabel_WhoIsNotAPersonReadsAsBefore(t *testing.T) {
	r := Reader{ID: "alice", Names: map[string]string{"bob": "Bob", "dave": "You", "space": "Space"}}
	for name, c := range map[string]struct {
		c    model.StatusChange
		want string
	}{
		"their own":               {model.StatusChange{ActorType: "user", ChangedBy: "alice"}, "you"},
		"another person":          {model.StatusChange{ActorType: "user", ChangedBy: "bob"}, "Bob"},
		"a person called You":     {model.StatusChange{ActorType: "user", ChangedBy: "dave"}, "another member"},
		"a person without a name": {model.StatusChange{ActorType: "user", ChangedBy: "carol"}, "another member"},
		"a stored name":           {model.StatusChange{ActorType: "user", ChangedBy: "bob", ActorName: "laptop"}, "laptop"},
		"no id":                   {model.StatusChange{ActorType: "user"}, "you"},
		"an old one, no type":     {model.StatusChange{ChangedBy: "space"}, "unknown"},
		"an agent":                {model.StatusChange{ActorType: "agent", ChangedBy: "bob"}, "agent"},
		"an agent with a name":    {model.StatusChange{ActorType: "agent", ChangedBy: "key", ActorName: "planner"}, "planner"},
		"a system step":           {model.StatusChange{ActorType: "user", ChangedBy: "system"}, "system"},
	} {
		c.c.ChangedAt = utc.Now()
		assert.Equal(t, c.want, fromStatusHistory([]model.StatusChange{c.c}, r)[0].ChangedBy, name)
		assert.Equal(t, c.want, appendStatusAndClaims(nil, &model.Task{StatusHistory: []model.StatusChange{c.c}}, r)[0].Source, name)
	}
}

// A token of the reader is not the reader: its claim keeps the name of the agent.
func TestClaimHolder_AnAgentOfTheReaderIsNotYou(t *testing.T) {
	now := utc.Now()
	tk := &model.Task{Claim: &model.Claim{ActorID: "key", ActorType: "agent", OwnerID: "alice", ExpiresAt: now.Add(time.Hour)}}
	tk.ClaimLog = []model.ClaimEvent{
		{Action: model.ClaimActionClaimed, ByID: "key", ByType: "agent"},
		{Action: model.ClaimActionReleased, ByID: "alice", ByType: "user", Holder: "agent", HolderID: "key"},
	}
	r := Reader{ID: "alice"}
	ev := appendStatusAndClaims(nil, tk, r)
	assert.Equal(t, "agent", ev[0].Source)
	assert.Equal(t, "released the claim of agent", ev[1].Text)
	assert.Equal(t, "agent", claimHolder(tk, now, r))
	assert.Equal(t, "agent", BuildAgent(tk, nil, now, r).Who)
	assert.Empty(t, Others("alice", append(AgentPeople(tk), HolderPeople([]*model.Task{tk}, now)...)))
}

func TestClaimChip_OnlyTheNameOfAnAgentIsShortened(t *testing.T) {
	assert.Equal(t, "you · design", (&TaskItem{ClaimedBy: "you · design"}).claimChip())
	assert.Equal(t, "claude hook", (&TaskItem{ClaimedBy: "claude hook · key a1b2c3", ClaimIsAgent: true}).claimChip())
}
