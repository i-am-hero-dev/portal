package views

import (
	"time"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// personID is the id of an entry that says a person did it and stores no name, else "".
func personID(actorType, name, id string) string {
	if actor.Type(actorType) != actor.TypeUser || name != "" {
		return ""
	}
	return id
}

// statusPerson is the person who made the change, "" when the stored label stays.
func statusPerson(c *model.StatusChange) string {
	if c.ChangedBy == actor.DisplaySystem { // a system step whatever type it recorded
		return ""
	}
	return personID(c.ActorType, c.ActorName, c.ChangedBy)
}

func eventPerson(e *model.ClaimEvent) string { return personID(e.ByType, e.ByName, e.ByID) }

func claimPerson(c *model.Claim) string { return personID(c.ActorType, c.ActorName, c.ActorID) }

// releasedOf says whether log[i] released the claim of somebody else, and of which person;
// "" keeps the stored name. A release has no type of the holder: their last claim before it has.
func releasedOf(log []model.ClaimEvent, i int) (person string, other bool) {
	e := &log[i]
	if e.Action != model.ClaimActionReleased || e.Holder == "" || e.ReleasedOwn() {
		return "", false
	}
	if e.HolderID == "" || e.Holder != actor.DisplayOwner { // any other label is a stored name
		return "", true
	}
	for j := i - 1; j >= 0; j-- {
		if c := &log[j]; c.Action == model.ClaimActionClaimed && actor.Holds(c.ByID, e.HolderID) {
			if eventPerson(c) == "" {
				return "", true
			}
			return e.HolderID, true
		}
	}
	return "", true
}

// HistoryPeople are the people whom the status history names by their id.
func HistoryPeople(t *model.Task) []string {
	var ids []string
	for i := range t.StatusHistory {
		ids = append(ids, statusPerson(&t.StatusHistory[i]))
	}
	return ids
}

// ActivityPeople are the people whom the activity log names by their id.
func ActivityPeople(t *model.Task, comments []*model.Comment) []string {
	ids := append(CommentPeople(comments), HistoryPeople(t)...)
	for _, tc := range t.TagHistory {
		ids = append(ids, tc.ByID)
	}
	for _, lc := range t.LinkHistory {
		ids = append(ids, lc.ByID)
	}
	for i := range t.HeldLog {
		ids = append(ids, t.HeldLog[i].ByID)
	}
	for i := firstShownClaim(t); i < len(t.ClaimLog); i++ {
		of, _ := releasedOf(t.ClaimLog, i)
		ids = append(ids, eventPerson(&t.ClaimLog[i]), of)
	}
	return ids
}

// ScenarioPeople are the people whom the history of the selected scenario names by their id.
func (d *ScenarioPageData) ScenarioPeople() []string {
	if d.Sheet == nil {
		return nil
	}
	var ids []string
	for i := range d.Sheet.History {
		ids = append(ids, d.Sheet.History[i].ByID)
	}
	return ids
}

// NameHistory names the authors of that history as reader sees them.
func (d *ScenarioPageData) NameHistory(reader Reader) {
	if d.Sheet == nil {
		return
	}
	for i := range d.Sheet.History {
		h := &d.Sheet.History[i]
		h.By = reader.label(h.ByID, h.By)
	}
}

// AgentPeople is the holder of the claim, whom the Agent tab names also after it ran out.
func AgentPeople(t *model.Task) []string {
	if t.Claim == nil {
		return nil
	}
	return []string{claimPerson(t.Claim)}
}

// HolderPeople are the people who hold an active claim on one of the tasks.
func HolderPeople(tasks []*model.Task, now time.Time) []string {
	var ids []string
	for _, t := range tasks {
		if t.Claim.ActiveAt(now) {
			ids = append(ids, claimPerson(t.Claim))
		}
	}
	return ids
}

// firstShownClaim is where Task.NewestClaims begins in the whole claim log.
func firstShownClaim(t *model.Task) int { return len(t.ClaimLog) - len(t.NewestClaims()) }
