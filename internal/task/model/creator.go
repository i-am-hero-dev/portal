package model

import "iamhero.dev/pkg/actor"

// Creator is who created a task: a person, an agent session or the system. It
// is written once, with the task. Tasks from before it was stored have none,
// and nothing is guessed for them.
type Creator struct {
	// ID is the actor id: a user id, "<token>#<session>" of an agent, or the
	// name of a system part.
	ID   string `bson:"id"             json:"id"`
	Type string `bson:"type"           json:"type"` // user, agent or system
	Name string `bson:"name,omitempty" json:"name,omitempty"`
}

// By names the creator as the other histories do; "unknown" when none is stored.
func (c *Creator) By() string {
	if c == nil {
		return actor.DisplayUnknown
	}
	return actor.DisplayName(actor.Type(c.Type), c.Name, c.ID)
}
