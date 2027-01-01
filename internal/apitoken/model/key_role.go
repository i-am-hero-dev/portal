package model

import "slices"

// Scopes that a role gives. A key without a role never lists them: its
// tasks:write covers the first three (partsOfWrite) and never the last one.
const (
	// ScopeTasksWork: take a task, report on it, hand it over.
	ScopeTasksWork = "tasks:work"
	// ScopeTasksDispatch: hand out tasks, start runs and reviews.
	ScopeTasksDispatch = "tasks:dispatch"
	// ScopeReviewsWrite: give the verdict of a review.
	ScopeReviewsWrite = "reviews:write"
	// ScopeOrchestratorManage: read and change the settings of a project's
	// orchestrator. Only a key of the project manager has it, and no run ever.
	ScopeOrchestratorManage = "orchestrator:manage"
)

// partsOfWrite is what tasks:write meant before keys had roles. A key without a
// role keeps it.
var partsOfWrite = []string{ScopeTasksWork, ScopeTasksDispatch, ScopeReviewsWrite}

// Roles of a key.
const (
	KeyProductOwner   = "product_owner"
	KeyProjectManager = "project_manager"
	KeyDispatcher     = "dispatcher"
	KeyTechnicalLead  = "technical_lead"
	KeyFinance        = "finance"
	KeyExecutor       = "executor"
)

// KeyRole is a named set of scopes. Each role speaks for one thing, and the
// rights that must not meet in one hand are in different roles.
type KeyRole struct {
	ID, Name string
	Advocate string // what it speaks for
	Who      string // who holds it
	May      string
	Never    string
	// Scopes is empty for a role that only a signed-in person has: no key can
	// be made for it.
	Scopes []string
}

// KeyRoles are all roles, in the order people read them.
var KeyRoles = []KeyRole{
	{
		ID: KeyProductOwner, Name: "Product owner", Advocate: "the product", Who: "you, signed in",
		May: "do everything; the only one who changes the PRD",
	},
	{
		ID: KeyProjectManager, Name: "Project manager", Advocate: "the process", Who: "the session you manage the project with",
		May:    "read everything, create and change tasks, set up the orchestrator (executors, sessions, heartbeat, goal, pause), decide releases",
		Never:  "take tasks, give verdicts, raise the daily limit",
		Scopes: []string{ScopeTasksRead, ScopeTasksWrite, ScopeReleasesWrite, ScopeOrchestratorManage},
	},
	{
		ID: KeyDispatcher, Name: "Dispatcher", Advocate: "the flow of the team", Who: "the orchestrator",
		May:    "hand out tasks, start runs and reviews, create and close tasks",
		Never:  "change its own settings or limit, take tasks, give verdicts",
		Scopes: []string{ScopeTasksRead, ScopeTasksWrite, ScopeTasksDispatch},
	},
	{
		ID: KeyTechnicalLead, Name: "Technical lead", Advocate: "the technology", Who: "the reviewer, such as Codex",
		May:    "read tasks, give the verdict of a review it was given",
		Never:  "take, change or hand out tasks",
		Scopes: []string{ScopeTasksRead, ScopeReviewsWrite},
	},
	{
		ID: KeyFinance, Name: "Finance", Advocate: "the money", Who: "you, signed in; iamhero keeps to the limit",
		May: "set and raise the daily limit",
	},
	{
		ID: KeyExecutor, Name: "Executor", Advocate: "the task", Who: "sessions and runs that do tasks",
		May:    "take tasks, comment, report, hand over",
		Never:  "give verdicts, hand out tasks, change settings",
		Scopes: []string{ScopeTasksRead, ScopeTasksWrite, ScopeTasksWork},
	},
}

// FindKeyRole returns the role with this id, nil when there is none.
func FindKeyRole(id string) *KeyRole {
	i := slices.IndexFunc(KeyRoles, func(r KeyRole) bool { return r.ID == id })
	if i < 0 {
		return nil
	}
	return &KeyRoles[i]
}

// RoleScopes are the scopes of a role, a copy the caller may add to.
func RoleScopes(id string) []string {
	if r := FindKeyRole(id); r != nil {
		return slices.Clone(r.Scopes)
	}
	return nil
}

// RoleName is what people call the role of the key, "" without one.
func RoleName(id string) string {
	if r := FindKeyRole(id); r != nil {
		return r.Name
	}
	return ""
}

// HasScope reports whether the key carries scope s. Write implies read.
func (t *Token) HasScope(s string) bool {
	if s == ScopeOrchestratorManage && (t.IsRun() || t.Role != KeyProjectManager) {
		return false // whatever is stored
	}
	return slices.ContainsFunc(t.Scopes, func(have string) bool {
		return have == s || have == ScopeTasksWrite && (s == ScopeTasksRead || t.Role == "" && slices.Contains(partsOfWrite, s))
	})
}

// Lacks says why the key may not do what needs scope s.
func (t *Token) Lacks(s string) string {
	if name := RoleName(t.Role); name != "" {
		return "api token lacks the " + s + " scope: it is a key for the role " + name
	}
	return "api token lacks the " + s + " scope"
}
