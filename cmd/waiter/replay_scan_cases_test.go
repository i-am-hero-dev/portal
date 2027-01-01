package main

import "iamhero.dev/pkg/temporaltest"

// scanCases: two repos, of which one cannot be read, and a scan that was turned off.
func scanCases() []temporaltest.Case {
	in := `{"tenantID":"acme","projectID":"` + exampleID + `"}`
	return []temporaltest.Case{
		// The history "done" of the sweep is from before the step that holds commits.
		{Workflow: "secscan.sweep", Name: "holds"},
		{Workflow: "secscan.project", Name: "turned-off", Input: in, Answers: answers{"secscan.begin": gives(`{"over":true}`)}},
		{Workflow: "secscan.project", Name: "two-repos", Input: in, Answers: answers{
			"secscan.begin": gives(`{"at":"2026-01-02T03:04:05Z","repos":["acme/shop","acme/site"]}`),
			"secscan.list":  gives(`{"repo":"acme/shop","from":"a","head":"c","shas":["b","c"]}`),
			"secscan.pin":   gives(`{"repo":"acme/shop","from":"a","head":"c"}`, `{"repo":"acme/site","problem":"the iamhero GitHub App cannot read this repo"}`),
			"secscan.read":  gives(`{"found":1}`),
		}},
		{Workflow: "secscan.project", Name: "not-in-full", Input: in, Before: []string{"ask-the-branch-after-a-read-problem"}, Answers: answers{
			"secscan.begin": gives(`{"at":"2026-01-02T03:04:05Z","repos":["acme/shop"]}`),
			"secscan.pin":   gives(`{"repo":"acme/shop","from":"a","head":"b"}`),
			"secscan.list":  gives(`{"repo":"acme/shop","from":"a","head":"b","shas":["b"]}`),
			"secscan.read":  gives(`{"found":0,"problem":"commit b has a change that is too large for GitHub to show"}`),
		}},
		{Workflow: "secscan.project", Name: "not-in-full-asked", Input: in, Answers: answers{
			"secscan.begin":   gives(`{"at":"2026-01-02T03:04:05Z","repos":["acme/shop"]}`),
			"secscan.pin":     gives(`{"repo":"acme/shop","from":"a","head":"b"}`),
			"secscan.list":    gives(`{"repo":"acme/shop","from":"a","head":"b","shas":["b"]}`),
			"secscan.read":    gives(`{"found":0,"problem":"commit b has a change that is too large for GitHub to show"}`),
			"secscan.lasting": gives(`{"repo":"acme/shop","from":"a","head":"b","problem":"commit b has a change that is too large for GitHub to show","lasting":true}`),
		}},
		{Workflow: "secscan.project", Name: "a-model-reads", Input: in, Answers: answers{
			"secscan.begin":       gives(`{"at":"2026-01-02T03:04:05Z","repos":["acme/shop"],"models":true}`),
			"secscan.pin":         gives(`{"repo":"acme/shop","from":"a","head":"b"}`),
			"secscan.list":        gives(`{"repo":"acme/shop","from":"a","head":"b","shas":["b"]}`),
			"secscan.read":        gives(`{"found":0}`),
			"secscan.read_list":   gives(`{"repo":"acme/shop","from":"a","head":"b","shas":["b"]}`),
			"secscan.read_commit": gives(`{"found":1}`),
		}},
		{Workflow: "secscan.project", Name: "no-model-could-read", Input: in, Answers: answers{
			"secscan.begin":       gives(`{"at":"2026-01-02T03:04:05Z","repos":["acme/shop"],"models":true}`),
			"secscan.pin":         gives(`{"repo":"acme/shop","from":"a","head":"c"}`),
			"secscan.list":        gives(`{"repo":"acme/shop","from":"a","head":"c","shas":["b","c"]}`),
			"secscan.read":        gives(`{"found":0}`),
			"secscan.read_list":   gives(`{"repo":"acme/shop","from":"a","head":"c","shas":["b","c"]}`),
			"secscan.read_commit": gives(`{"why":"its author is not known"}`, `{}`),
			"secscan.lasting":     gives(`{"repo":"acme/shop","from":"a","head":"c","problem":"not read by a model: b: its author is not known","lasting":true}`),
		}},
	}
}
