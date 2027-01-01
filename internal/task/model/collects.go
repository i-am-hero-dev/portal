package model

import "iamhero.dev/pkg/actor"

// FollowUpCreator is the system actor that creates the tasks of review findings. A person's
// task with the same name, and other system tasks, are not among them.
const FollowUpCreator = "review-follow-up"

// CollectsFindings reports whether iamhero made t to collect the findings about another task.
func (t *Task) CollectsFindings() bool {
	return t.CreatedBy != nil && t.CreatedBy.Type == string(actor.TypeSystem) && t.CreatedBy.ID == FollowUpCreator
}
