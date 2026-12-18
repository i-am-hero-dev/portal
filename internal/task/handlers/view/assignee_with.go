package view

import "iamhero.dev/internal/task"

// WithPeople lets the task page name the assignee in its head.
func (h *Handler) WithPeople(p task.People) *Handler {
	h.people = p
	return h
}

// WithPeople lets the live head name the assignee, like the first render.
func (h *DeliveryHandler) WithPeople(p task.People) *DeliveryHandler {
	h.people = p
	return h
}
