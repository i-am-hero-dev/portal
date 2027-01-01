package main

import (
	"time"

	"iamhero.dev/pkg/temporaltest"
)

// publishCases are the ends of the release of a library.
func publishCases() []temporaltest.Case {
	in := `{"TenantID":"acme","TaskID":"` + exampleID + `","QuestionID":"Q2"}`
	asked := gives(`{"repo":"acme/lib","version":"v1.2.0","sha":"c0ffee"}`)
	green := gives(`{"Done":true,"OK":true,"URL":"https://github.com/acme/private/actions/runs/1"}`)
	return []temporaltest.Case{
		{Workflow: "PublishLibrary", Name: "published", Input: in, Answers: answers{"PublishStartCheck": asked, "PublishReadCheck": green, "PublishIsOut": gives("true")}},
		{Workflow: "PublishLibrary", Name: "not-accepted", Input: in, Answers: answers{"PublishStartCheck": gives("null")}},
		{Workflow: "PublishLibrary", Name: "check-red", Input: in, Answers: answers{"PublishStartCheck": asked, "PublishReadCheck": gives(`{"Done":true,"OK":false}`)}},
		{Workflow: "PublishLibrary", Name: "looked-twice", Input: in, Steps: steps{pass(30 * time.Second), pass(30 * time.Second)}, Answers: answers{
			"PublishStartCheck": asked, "PublishReadCheck": append(gives(`{"Done":false}`), green...), "PublishIsOut": gives("false", "true"),
		}},
	}
}
