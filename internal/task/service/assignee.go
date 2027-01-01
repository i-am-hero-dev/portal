package service

import (
	"context"
	"strings"

	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/errx"
)

// SetPeople installs the member directory that assignees are checked
// against. A setter like the other hub-wired parts: the directory needs the
// tenant registry and the user records, which are built elsewhere. Without
// it (workers, most unit tests) any assignee is stored as given.
func (s *TaskService) SetPeople(p task.People) { s.people = p }

// resolveAssignee turns what a caller sent into the id of a member of the
// current tenant. "" stays "" (unassigned). The web form sends ids; an
// agent may send the member's name, which works when exactly one member has
// it (case-insensitive). Anything else is a validation error that lists the
// members, so a caller can correct itself without a second tool.
func (s *TaskService) resolveAssignee(ctx context.Context, given string) (string, error) {
	given = strings.TrimSpace(given)
	if given == "" || s.people == nil {
		return given, nil
	}
	list, err := s.people.Members(ctx)
	if err != nil {
		return "", err
	}
	var byName []string
	for _, p := range list {
		if p.ID == given {
			return p.ID, nil
		}
		if strings.EqualFold(p.Name, given) {
			byName = append(byName, p.ID)
		}
	}
	if len(byName) == 1 {
		return byName[0], nil
	}
	names := make([]string, 0, len(list))
	for _, p := range list {
		names = append(names, p.Name)
	}
	if len(byName) > 1 {
		return "", errx.Validation("more than one member is called \"" + given + "\": use the user id")
	}
	return "", errx.Validation("the assignee must be a member of this workspace; members: " + strings.Join(names, ", "))
}
