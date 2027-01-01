package task

// CommentPanel selects the fields and rows used by a task-page panel.
type CommentPanel uint8

const (
	ActivityComments CommentPanel = iota
	AgentNotes
	ReportComments
)
