package hookcli

import (
	"encoding/json"
	"regexp"
	"strings"
)

var (
	// noPushRE is what git prints when a push changed nothing.
	noPushRE = regexp.MustCompile(`Everything up-to-date|\[(remote )?rejected\]|failed to push some refs`)
	// pushedRE is the start of what it prints when one changed something.
	pushedRE = regexp.MustCompile(`(?m)^To \S+\n [ +*] `)
	// brokenRE is what make prints when a target failed, also when the exit
	// code is lost (`make deploy | tail`).
	brokenRE = regexp.MustCompile(`(?m)^g?make(\[\d+\])?: \*\*\* `)

	endedIDRE   = regexp.MustCompile(`<tool-use-id>([^<]+)</tool-use-id>`)
	endedCodeRE = regexp.MustCompile(`\(exit code (\d+)\)</summary>`)
)

// readResult reads what Claude Code adds to the result of a command. A
// background command gets this at its start and its end later, see
// backgroundEnd.
func readResult(raw json.RawMessage) (res callResult, background bool) {
	var r struct {
		TaskID string `json:"backgroundTaskId"`
		Stdout string `json:"stdout"`
		Stderr string `json:"stderr"`
		Git    struct {
			Push json.RawMessage `json:"push"`
		} `json:"gitOperation"`
	}
	var out string
	if json.Unmarshal(raw, &out) != nil { // a failed call has its output as a string here
		if json.Unmarshal(raw, &r) != nil {
			return callResult{}, false
		}
		out = r.Stdout + "\n" + r.Stderr
	}
	return callResult{
		pushed: len(r.Git.Push) > 0 || pushedRE.MatchString(out),
		noPush: noPushRE.MatchString(out),
		broken: brokenRE.MatchString(out),
	}, r.TaskID != ""
}

// backgroundEnd reads the notification Claude Code queues when a background
// command ends. One that was stopped or killed counts as failed.
func backgroundEnd(text string) (toolUseID string, failed, ok bool) {
	id := endedIDRE.FindStringSubmatch(text)
	if !strings.HasPrefix(text, "<task-notification>") || id == nil {
		return "", false, false
	}
	code := endedCodeRE.FindStringSubmatch(text)
	failed = !strings.Contains(text, "<status>completed</status>") || code != nil && code[1] != "0"
	return id[1], failed, true
}
