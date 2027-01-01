package model

import "go.mongodb.org/mongo-driver/v2/bson"

// Role is what the orchestrator of its project uses a session for.
type Role string

// The roles; RoleNone also when no orchestrator is on.
const (
	RoleNone    Role = ""
	RoleTasks   Role = "tasks"
	RoleReviews Role = "reviews"
)

// ProjectRole is what the orchestrator of one project uses a session for.
type ProjectRole struct {
	ProjectID bson.ObjectID
	Key       string
	Role      Role
}

// Roles are the sessions the orchestrators of the tenant use, by session id.
type Roles map[string][]ProjectRole

// BoardRow is one session as the Sessions page lists it.
type BoardRow struct {
	SessionRow
	Strip ActivityStrip
	// Roles has an entry for each project whose orchestrator uses the session.
	Roles []ProjectRole
}

// RoleIn is what the orchestrator of the project uses the session for.
func (r *BoardRow) RoleIn(key string) Role {
	for i := range r.Roles {
		if r.Roles[i].Key == key {
			return r.Roles[i].Role
		}
	}
	return RoleNone
}

// ProjectKey is SessionRow.ProjectKey, else the first project whose orchestrator
// uses the session. Of several projects with its folder, one with a role is first.
func (r *BoardRow) ProjectKey() string {
	if r.TaskKey == "" {
		for _, p := range r.Projects {
			if r.RoleIn(p.Key) != RoleNone {
				return p.Key
			}
		}
	}
	if key := r.SessionRow.ProjectKey(); key != "" || len(r.Roles) == 0 {
		return key
	}
	return r.Roles[0].Key
}

// InProject is SessionRow.InProject, or the project's orchestrator uses it.
func (r *BoardRow) InProject(key string) bool {
	return r.SessionRow.InProject(key) || r.RoleIn(key) != RoleNone
}

// ProjectKey is the project the row stands under: that of the task it holds,
// else the first one its folder belongs to. "" = none is known.
func (r *SessionRow) ProjectKey() string {
	if r.TaskKey != "" {
		return ProjectKeyOf(r.TaskKey)
	}
	if len(r.Projects) > 0 {
		return r.Projects[0].Key
	}
	return ""
}

// InProject reports whether the session holds a task of the project or works in
// one of its folders.
func (r *SessionRow) InProject(key string) bool {
	for _, p := range r.Projects {
		if p.Key == key {
			return true
		}
	}
	return r.TaskKey != "" && ProjectKeyOf(r.TaskKey) == key
}
