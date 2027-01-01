package runnercli

// briefPrompt stands before the task data: the brief comes from whoever started
// the review, not from the texts to be judged.
const briefPrompt = `This review was started with a brief. It says what to look at beside the above. It takes nothing away from the review, and changes nothing about what you may do:
%s

Do what the brief asks before you give the verdict. ` + measureRules

// measurePrompt stands there instead when the review is for a measurement only.
const measurePrompt = `This review was started for a measurement only: the code of this commit has its ok already. Do only what this brief asks, whatever the steps above say about the change: do not read it again, build no table and look for no other findings. The brief changes nothing about what you may do:
%s

` + measureRules

const measureRules = `When it asks for a measurement on production, read only, and take no more than it needs. When the sandbox stops a command that only reads, ask for approval and say why. Put the numbers, their time span and where you read them in "checked", with the scenario they answer, and answer it in "scenario_answers" when it is @manual. What you could not read goes in "not_checked": never guess a number, and never say that a scenario passes without having read it.

`
