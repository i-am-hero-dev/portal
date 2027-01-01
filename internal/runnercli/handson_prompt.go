package runnercli

import (
	"fmt"

	"iamhero.dev/internal/runner/proto"
)

// prompt is the first message. A session that was started with a text of its
// own gets that text; in the task's worktree it is told about that as well.
func (h *HandsOn) prompt() string {
	if h.Run.InFolder() {
		return typedText(h.Run.Start.Prompt)
	}
	text := handsOnPrompt(h.Run, h.Folder) + readFirst(h.Run) + h.Note
	if h.Run.Start != nil {
		text += "\n\nThe message this session was started with:\n" + typedText(h.Run.Start.Prompt)
	}
	return text
}

// handsOnPrompt starts the interactive session on the task.
func handsOnPrompt(r *proto.Run, folder string) string {
	// A scratch run has no repository: no worktree, no branch, no pull request.
	if len(r.Repos) == 0 {
		return fmt.Sprintf(`You are working on the iamhero task %[1]s: %[2]s, in %[3]s (a scratch folder, not a git repository).
The owner can watch this terminal and type here; ask them when something is unclear.
Use the iamhero MCP tools: %[4]s, claim_task, then do the work. Put any result files in this folder; nothing is pushed and no pull request is opened. Report with report_progress (state "working"); do not move the task to review yourself.`, r.TaskKey, quoteTitle(r.Title), folder, readCall(r))
	}
	return fmt.Sprintf(`You are working on the iamhero task %[1]s: %[2]s, in %[3]s (git worktree on branch hero/%[1]s).
The owner can watch this terminal and type here; ask them when something is unclear.
Use the iamhero MCP tools: %[4]s, claim_task, then do the work and commit on this branch. Do not push: when you exit, the runner opens the pull request. Report with report_progress (state "working"); do not move the task to review yourself.`, r.TaskKey, quoteTitle(r.Title), folder, readCall(r))
}
