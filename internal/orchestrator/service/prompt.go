package service

import (
	_ "embed" // the rules of an orchestrator run
	"encoding/json"
	"fmt"
	"strings"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

//go:embed rules.md
var rules string

// chosen are the sessions of the settings that a run is told of.
type chosen struct {
	tasks, reviews known
	noneMay        bool // the keys of all chosen reviewers allow no review
}

// known are the sessions that are surely open. unread: of others nobody knows it now.
type known struct {
	open   []string
	unread bool
}

// names lists them; none is what to say when all of them ended.
func (k known) names(none string) string {
	switch {
	case !k.unread && len(k.open) == 0:
		return none
	case !k.unread:
		return strings.Join(k.open, ", ")
	case len(k.open) == 0:
		return "not known, the read failed: use none now"
	}
	return strings.Join(k.open, ", ") + ". Others could not be read: do not use them"
}

// prompt is the message of one tick: the goal and the limits, the state the last
// one left, then what woke it. All of it comes every time, because the session
// sums up its older messages. The rules are its system prompt, which nothing of the run
// may stand in: the model finds it in its cache only when it is the same.
// Titles can be written by anyone, so they are quoted as JSON and the rules say
// that they are data.
func prompt(projectKey string, open *chosen, st *orchestrator.State, goal *taskmodel.Task, mv *orchestrator.Moves, left *model.Run, wake string) (string, error) {
	title, err := json.Marshal(goal.Title)
	if err != nil {
		return "", fmt.Errorf("quote the goal: %w", err)
	}
	why, err := json.Marshal(strings.TrimSpace(wake))
	if err != nil {
		return "", fmt.Errorf("quote what woke the run: %w", err)
	}
	state := "nothing is stored: read what is going on"
	if left != nil {
		text, serr := json.Marshal(left.State)
		if serr != nil {
			return "", fmt.Errorf("quote the state: %w", serr)
		}
		state = "written " + left.EndedAt.UTC().Format("2006-01-02 15:04 UTC") + ": " + string(text)
	}
	set := st.Settings
	reviews := "iamhero starts one by itself for every hand-over with a commit"
	if !st.ReviewsAll {
		reviews = "iamhero starts none by itself, except where the tier of a task asks for one"
	}
	hosted := "none: for Claude's work name a session"
	if st.HostsReviews {
		hosted = "yes, with start_review, the reviewer Codex and no session_id"
	}
	noReviewers := "none"
	if len(set.Reviewers) > 0 && !open.noneMay { // start_review goes by the settings
		noReviewers = "none, the chosen ones ended. start_review still refuses a session for tasks"
	}
	runs := "none: start a run for each task"
	if mv.Held != "" {
		runs += " that may start, see New tasks"
	}
	sessions, reviewers := open.tasks.names(runs), open.reviews.names(noReviewers)
	reached := ""
	if goal.Status == taskmodel.StatusDone {
		reached = " It is done: work on the other open tasks of the project, as the rules say."
	}
	return fmt.Sprintf(`# This run

- Project: %s. Give it as project_key.
- Goal: %s, titled %s. Read it with get_task.%s
- Runs you started that may be live at once: %d.
- Open sessions of the owner you may hand tasks to: %s.
- Open sessions of the owner that only review: %s.
- Reviews: %s.
- Codex reviews hosted on the runner of the owner: %s.
- Nobody has: %s.%s
- To move: %s.
- The state the last tick left: %s
- What woke you: %s
`, projectKey, goal.Key, title, reached, set.Executors, sessions, reviewers, reviews, hosted, nobodyHas(projectKey, mv), heldLine(mv), toMove(mv), state, why), nil
}

// heldLine is the line that keeps a run from starting new tasks, "" for none.
func heldLine(mv *orchestrator.Moves) string {
	if mv.Held == "" {
		return ""
	}
	return "\n- New tasks: " + mv.Held + ". Start or move none that is not critical."
}

// nobodyHas names the tasks that can be started, so that a run weighs all of them and not
// only the one that woke it.
func nobodyHas(projectKey string, mv *orchestrator.Moves) string {
	// A run's token is refused a list_tasks that names no project.
	list := "read `list_tasks` with `project_key` " + projectKey
	switch {
	case !mv.NobodyRead:
		return "not known, " + list
	case len(mv.Nobody) == 0:
		return "nothing"
	}
	tasks := make([]string, len(mv.Nobody))
	for i, t := range mv.Nobody {
		tasks[i] = t.TaskKey + " " + t.Priority
		switch t.Step {
		case orchestrator.StepApproved:
			tasks[i] += " (approved)"
		case orchestrator.StepOpenPR, orchestrator.StepBack:
			tasks[i] += " (back)" // not a new task: the limit does not hold it
		}
		if t.Settle {
			tasks[i] += " (its text)"
		}
		switch t.Reading {
		case model.TextUnread:
			tasks[i] += " (needs its text read: start_review kind task)"
		case model.TextBeingRead:
			tasks[i] += " (its text is being read)"
		}
	}
	if n := fitting(tasks, maxNobodyText); n < len(tasks) {
		tasks = append(tasks[:n], fmt.Sprintf("%d more: %s", len(tasks)-n, list))
	}
	return strings.Join(tasks, "; ")
}

// toMove names the unclaimed tasks at busy sessions while another one is free.
func toMove(mv *orchestrator.Moves) string {
	if len(mv.Tasks) == 0 || len(mv.Free) == 0 {
		return "nothing"
	}
	var waits, free []string
	for _, t := range mv.Tasks {
		waits = append(waits, t.TaskKey+" waits unclaimed for session "+plainSession(t.SessionID)+", which is busy")
	}
	if n := fitting(waits, maxMoveText); n < len(waits) {
		more := fmt.Sprintf("%d more tasks wait like this: read work_in_flight", len(waits)-n)
		waits = append(waits[:n], more)
	}
	for _, id := range mv.Free {
		free = append(free, plainSession(id))
	}
	return strings.Join(waits, "; ") + ". Free now: " + strings.Join(free, ", ")
}
