package views

// TagsView is the data of the tags row on the task page. The chips are built
// by the handler (label, colour class, URLs), so the template only prints.
type TagsView struct {
	TaskID string
	Tags   []TagChip
}

// TagChip is one tag of a task: "home" or "pipeline:review@v1".
type TagChip struct {
	// Label is the whole tag as typed, "key" or "key:value", with no space
	// around the colon (it is one token, copyable as written).
	Label string
	// Class is the highlighter colour of the tag's key.
	Class string
	// FilterURL lists the open tasks that carry this tag (key and value).
	FilterURL string
	// RemoveURL deletes this one key:value from the task.
	RemoveURL string
}

// tagsTriggers refreshes the row when the task changes (an agent set a tag
// over MCP), after any GTD edit, and on the slow poll while the stream is down.
func tagsTriggers(taskID string) string {
	return "task-changed-" + taskID + " from:body, task-changed from:body, gtd-changed from:body, " + offlinePoll
}

// tagsSkip holds a refresh while the add field has focus, so a push cannot
// drop what is being typed; one catch-up refresh runs when focus leaves.
func tagsSkip() string {
	return skipWhile("task-changed gtd-changed", "free", "#task-tags :focus")
}
