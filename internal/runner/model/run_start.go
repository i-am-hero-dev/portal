package model

import (
	"path/filepath"
	"strings"
)

// RunStart is how a scheduled message that found no live session starts one:
// a hands-on run in a given folder with a given first prompt.
type RunStart struct {
	// Folder of the machine to open Claude in, instead of one of the run's own.
	// "" = the session works in the task's own copy of the run's repo.
	Folder string `bson:"folder"`
	Prompt string `bson:"prompt"`
	// On is the name of the machine the run was queued for.
	On string `bson:"on"`
}

// InFolder: the session works in a folder a person chose.
func (r *Run) InFolder() bool { return r.Start != nil && r.Start.Folder != "" }

// Checkout is a checkout of the owner that a runner's repo is bound to.
type Checkout struct {
	Repo   string `bson:"repo"   json:"repo"`
	Folder string `bson:"folder" json:"folder"`
}

// SharedCheckout names the repo whose bound checkout the folder is in, ""
// when it is in none. Claude's own worktrees lie inside the checkout and are
// folders of their own.
func (s *Status) SharedCheckout(folder string) string {
	for _, c := range s.Checkouts {
		rel, err := filepath.Rel(strings.ToLower(c.Folder), strings.ToLower(folder)) // a Mac does not mind the case
		if err == nil && filepath.IsLocal(rel) && !strings.HasPrefix(rel+"/", ".claude/worktrees/") {
			return c.Repo
		}
	}
	return ""
}

// FirstMessage is what a hosted session is told first. hasRules: its agent was
// started with the rules of the orchestrator, so the message leaves them out.
func (r *Run) FirstMessage(hasRules bool) string {
	if r.Orchestrator != nil {
		if hasRules || r.Orchestrator.Rules == "" {
			return r.Orchestrator.Prompt
		}
		return r.Orchestrator.Rules + "\n" + r.Orchestrator.Prompt
	}
	if r.CommitReview != nil {
		return "Do the review that the file " + ReviewPromptFile + " in your folder asks for. Read that file first, all of it: iamhero wrote it."
	}
	if r.Start != nil && r.Start.Prompt != "" {
		return r.Start.Prompt
	}
	return r.Title
}
