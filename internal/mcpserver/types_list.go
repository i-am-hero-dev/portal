package mcpserver

// ListTasksIn filters list_tasks.
type ListTasksIn struct {
	ProjectKey string `json:"project_key,omitempty" jsonschema:"project key such as HERO; omit to list all projects"`
	Status     string `json:"status,omitempty" jsonschema:"only tasks in this status, e.g. todo, in_progress or hold (tasks that wait for something; their hold.back_to is the status they go back to)"`
	Tag        string `json:"tag,omitempty" jsonschema:"only tasks with this tag: key (home, errands also matches errands/hardware) or key:value (person:anna)"`
	OpenOnly   bool   `json:"open_only,omitempty" jsonschema:"hide done and cancelled tasks"`
	View       string `json:"view,omitempty" jsonschema:"GTD view: available (next actions; the tasks on hold come after the ready ones and carry hold), today, flagged, overdue, due_soon, someday (parked ideas); overrides status/open_only"`
	Unclaimed  bool   `json:"unclaimed,omitempty" jsonschema:"with view: hide tasks another agent has claimed"`
	Tier       string `json:"tier,omitempty" jsonschema:"only tasks whose effective tier is this name (fix, contract...); unknown = tasks whose tier is not known for gating (pending diff, no tier, no repo). A name also matches a task whose diff is pending or unavailable by its predicted name, although such a task is unknown for gating: combine with the get_task known flag before relying on it"`

	TaskKeys         []string `json:"task_keys,omitempty" jsonschema:"only these tasks (max 100), in one call: their status, depends_on, claim and creator. Not with view"`
	WithDependencies bool     `json:"with_dependencies,omitempty" jsonschema:"with task_keys: also every task they depend on, directly or through others. It stays inside project_key and names the others in not_followed; leave project_key out to follow them too"`
	CreatedBy        string   `json:"created_by,omitempty" jsonschema:"only tasks created by: user (a person), agent, system, unknown (created before iamhero stored it), a session id, or a part of the creator's name"`
	CreatedAfter     string   `json:"created_after,omitempty" jsonschema:"only tasks created at or after this time: YYYY-MM-DD (midnight UTC) or RFC3339"`
	CreatedBefore    string   `json:"created_before,omitempty" jsonschema:"only tasks created before this time: YYYY-MM-DD (midnight UTC) or RFC3339"`
}

// ListTasksOut is the list_tasks result (descriptions omitted for size).
type ListTasksOut struct {
	Tasks []TaskView `json:"tasks"`
	// NotFound are the task_keys that name no task in the projects asked for.
	NotFound []string `json:"not_found,omitempty"`
	// NotFollowed are dependencies in projects outside project_key: with_dependencies
	// stopped there. Leave project_key out to go on through them.
	NotFollowed []string `json:"not_followed,omitempty"`
}
