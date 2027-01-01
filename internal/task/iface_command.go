package task

import "context"

// CommandSender hands the owner's command to the Claude Code session that
// works on a task, through the session's channel, and returns the id of the
// session it went to. It fails, and queues nothing, when no session can
// receive it (none known, or none with a live channel): a command nobody
// reads must not look sent. Implemented by the agent inbox.
type CommandSender interface {
	SendCommand(ctx context.Context, taskID, text string) (sessionID string, err error)
}
