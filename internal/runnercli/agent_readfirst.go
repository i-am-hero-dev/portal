package runnercli

import (
	"fmt"

	"iamhero.dev/internal/runner/proto"
)

// maxReadFirst bounds the hub's text in the prompt, in characters.
const maxReadFirst = 1000

// readFirst adds what the hub says to read before the work.
func readFirst(r *proto.Run) string {
	text := []rune(r.ReadFirst)
	if len(text) == 0 {
		return ""
	}
	return "\n\n" + string(text[:min(len(text), maxReadFirst)])
}

// readCall is the call that reads the task. A hub that sends no text about it
// may not know the brief view yet.
func readCall(r *proto.Run) string {
	if r.ReadFirst == "" {
		return fmt.Sprintf(`get_task {"task_key":%q,"comments":true}`, r.TaskKey)
	}
	return fmt.Sprintf(`get_task {"task_key":%q,"view":"brief"}`, r.TaskKey)
}
