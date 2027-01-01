package main

import (
	"time"

	"iamhero.dev/pkg/temporaltest"
)

// epicQACases: an epic that needs nothing, one whose round is walked, and one that waits;
// the filing of a round in two batches, and one that stops because the epic changed.
func epicQACases() []temporaltest.Case {
	in := `{"tenantID":"acme","epicID":"` + exampleID + `","person":"alice"}`
	file := `{"tenantID":"acme","roundID":"` + exampleID + `"}`
	return []temporaltest.Case{
		{Workflow: "epicqa.rounds", Name: "nothing-to-do", Input: in, Answers: answers{"epicqa.look": gives(`"over"`)}},
		{
			Workflow: "epicqa.rounds", Name: "walked-then-over", Input: in,
			Answers: answers{"epicqa.look": gives(`"walking"`, `"walking"`, `"over"`)},
			Steps:   steps{signal("look", in), pass(62 * time.Second)},
		},
		{Workflow: "epicqa.rounds", Name: "waits-for-the-budget", Input: in, Answers: answers{"epicqa.look": gives(`"later"`)}},
		{
			Workflow: "epicqa.file", Name: "two-batches", Input: file,
			Answers: answers{"epicqa.file_link": gives(`{"Pending":12}`), "epicqa.file_write": gives(`{"Pending":2}`, `{"Pending":0}`)},
		},
		{
			Workflow: "epicqa.file", Name: "the-epic-changed", Input: file,
			Answers: answers{"epicqa.file_link": gives(`{"Pending":3}`), "epicqa.file_write": gives(`{"Pending":3,"Changed":"a newer commit"}`)},
		},
	}
}
