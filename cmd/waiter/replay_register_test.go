package main

import (
	"context"

	"go.temporal.io/sdk/worker"

	"iamhero.dev/internal/admin/probe"
	planningacts "iamhero.dev/internal/agent/temporal/activities"
	agentworkflows "iamhero.dev/internal/agent/temporal/workflows"
	watchdogtemporal "iamhero.dev/internal/agentevent/temporal"
	"iamhero.dev/internal/agentevent/transcriptjob"
	"iamhero.dev/internal/assignnotify"
	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/auth/mailjob"
	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/contextreview"
	demotemporal "iamhero.dev/internal/demo/temporal"
	"iamhero.dev/internal/dispatch"
	"iamhero.dev/internal/embedding"
	embedtemporal "iamhero.dev/internal/embedding/temporal"
	epicqatemporal "iamhero.dev/internal/epicqa/temporal"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/inboxtriage"
	"iamhero.dev/internal/limitwarn"
	"iamhero.dev/internal/mergeclose"
	"iamhero.dev/internal/objectjob"
	"iamhero.dev/internal/orchestrator/claimwaits"
	orchsvc "iamhero.dev/internal/orchestrator/service"
	orchtemporal "iamhero.dev/internal/orchestrator/temporal"
	pacetemporal "iamhero.dev/internal/pace/temporal"
	"iamhero.dev/internal/page"
	"iamhero.dev/internal/prci"
	"iamhero.dev/internal/prcommits"
	"iamhero.dev/internal/prheads"
	"iamhero.dev/internal/prtasks"
	"iamhero.dev/internal/publish"
	"iamhero.dev/internal/push/testjob"
	"iamhero.dev/internal/questiontriage"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/redisalarm"
	"iamhero.dev/internal/release/refresh"
	remindertemporal "iamhero.dev/internal/reminder/temporal"
	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/rulescheck"
	runnersvc "iamhero.dev/internal/runner/service"
	runnertemporal "iamhero.dev/internal/runner/temporal"
	scantemporal "iamhero.dev/internal/secscan/temporal"
	"iamhero.dev/internal/settingscheck"
	"iamhero.dev/internal/signupnotice"
	spendtemporal "iamhero.dev/internal/spend/temporal"
	"iamhero.dev/internal/task/holdtimer"
	"iamhero.dev/internal/task/prodcheck"
	"iamhero.dev/internal/taskreview"
	"iamhero.dev/internal/tenants/leave"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/internal/tierdiff"
	"iamhero.dev/internal/tierlabel"
	"iamhero.dev/internal/tierpredict"
	"iamhero.dev/internal/tierrefresh"
	"iamhero.dev/internal/webhook"
)

// registerWorkflows registers what the waiter does. Of the activities only the
// names are kept, so what they would work with stays empty.
func registerWorkflows(w worker.Worker) {
	probe.RegisterSampler(w, nil, nil)
	(&agentworkflows.PlanningWorkflow{}).Register(w)
	(&planningacts.PlanningActivities{}).Register(w)
	(&agentworkflows.StaleDetectionWorkflow{}).Register(w)
	(&planningacts.StaleDetectionActivities{}).Register(w)
	watchdogtemporal.Register(w, nil, nil)
	redisalarm.Register(w, nil, nil)
	transcriptjob.Register(w, nil)
	assignnotify.Register(w, &assignnotify.Activity{})
	attachment.RegisterDirectUploads(w, &attachment.Service{})
	mailjob.Register(w, nil, nil, nil, nil)
	automerge.Register(w, &automerge.Activity{})
	automerge.RegisterProject(w, &automerge.OpenPRs{})
	(&automerge.Sweep{}).Register(w)
	orchtemporal.Register(w, &orchtemporal.Activity{})
	orchtemporal.RegisterLogs(w, (*orchsvc.Service)(nil))
	orchtemporal.RegisterSweep(w, nil)
	orchtemporal.RegisterWaits(w, &claimwaits.Releaser{})
	contextreview.Register(w, &contextreview.Reviewer{})
	demotemporal.Register(w, nil)
	dispatch.Register(w, nil, nil, &dispatch.Jobs{})
	epicqatemporal.Register(w, &epicqatemporal.Activity{}, &epicqatemporal.Sweep{}, &epicqatemporal.Filing{})
	embedtemporal.RegisterStore(w, nil)
	embedtemporal.RegisterEmbed(w, (*embedding.Client)(nil))
	embedtemporal.RegisterSemantic(w, nil, nil, nil)
	embedtemporal.RegisterSweep(w, nil)
	embedtemporal.RegisterRelate(w, (*embedding.Relater)(nil))
	ghinstall.RegisterVerification(w, nil, nil)
	inboxtriage.Register(w, &inboxtriage.Triager{Store: &inboxtriage.Store{}})
	leave.Register(w, &leave.Cleaner{}, nil)
	limitwarn.Register(w, nil)
	rulescheck.Register(w, nil)
	objectjob.RegisterDeletes(w, nil)
	pacetemporal.Register(w, &pacetemporal.Activity{})
	page.RegisterCopyJobs(w, &page.Service{}, settingscheck.Results{}, nil)
	page.RegisterDirectUploads(w, &page.Service{})
	mergeclose.Register(w, &mergeclose.Activity{})
	mergeclose.RegisterSweep(w, &mergeclose.Sweep{})
	prci.Register(w, nil, nil)
	prcommits.Register(w, nil)
	prheads.Register(w, nil)
	prtasks.Register(w, nil)
	repofile.Register(w, nil)
	testjob.Register(w, nil, nil, settingscheck.Results{})
	publish.Register(w, &publish.Activity{})
	questiontriage.Register(w, &questiontriage.Triager{})
	questiontriage.RegisterSweep(w, &questiontriage.Sweeper{})
	(&reaction.Worker{Codex: &reaction.Codex{}}).Register(w)
	(&reaction.Sweeper{}).Register(w)
	(&testtrain.Looker{}).Register(w)
	refresh.Register(w, &refresh.Activity{})
	(&remindertemporal.Activities{}).Register(w)
	(&runnertemporal.Workflow{}).Register(w)
	(&runnertemporal.Activities{}).Register(w)
	runnertemporal.RegisterGitOperations(w, nil)
	runnertemporal.RegisterWeekCounts(w, (*runnersvc.WeekCounts)(nil))
	signupnotice.Register(w, &signupnotice.Activities{})
	spendtemporal.Register(w, nil)
	spendtemporal.RegisterEstimates(w, nil)
	holdtimer.Register(w, nil)
	prodcheck.Register(w, nil, nil, nil, nil)
	taskreview.Register(w, nil)
	taskreview.RegisterScheduled(w, nil, nil)
	tierdiff.Register(w, nil)
	tierlabel.Register(w, nil)
	(&tierlabel.Sweep{}).Register(w)
	tierpredict.Register(w, nil)
	tierpredict.RegisterSettle(w, nil)
	tierpredict.RegisterSweep(w, nil)
	scantemporal.Register(w, &scantemporal.Activities{})
	tierrefresh.Register(w, &tierrefresh.Activity{})
	webhook.RegisterDelivery(w, nil, nil, settingscheck.Results{}, nil, nil)
	registerGoalsSkill(w, nothing)
	registerReleaseManifest(w, nothing)
}

func nothing(context.Context) error { return nil }
