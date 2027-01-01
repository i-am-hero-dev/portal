package runnercli

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/taskkey"
)

// What a hosted session leaves besides commits: the files in its result folder
// (outdir.go) are attached to the task, and what its agent reported goes to
// review with them. Whether it reported anything is for the hub to say.

// worksForResult: the session works on a task, and what it leaves goes to
// review. A review, an orchestrator, Codex, and a session in a folder that a
// person chose do not.
func worksForResult(r *proto.Run) bool {
	return r.Mode == model.ModeAuto && !r.InFolder() && !r.Orchestrator && r.Review == nil && len(r.ReviewTasks) == 0 && r.Pipeline != model.CodexPipeline
}

// taskArgs tells the agent what its folder is, how to finish and who delivers,
// then notes: where its test services are, and what is left to merge.
func taskArgs(r *proto.Run, work, notes string) []string {
	if !worksForResult(r) {
		return nil
	}
	text, folders := "", Folders{Scratch: work}
	if worksInCopy(r, work) {
		folders = Folders{Repos: copiesIn(r, work)}
		text = fmt.Sprintf(`You work in %[1]s, a copy of %[2]s made for this task, on the git branch %[3]s.
- Commit every change you want to keep on this branch, with clear messages. Changes you leave uncommitted are not delivered.
- Do not push, do not create or switch branches and do not open a pull request: you have no git credentials. The runner delivers your commits when you finish.
`, work, strings.Join(r.Repos, ", "), taskkey.Branch(r.TaskKey))
	}
	text += fmt.Sprintf(`Use the iamhero MCP tools for the task %[1]s:
- Read it first with %[3]s. An attachment of the task may be your input: fetch it with attachment_download_url.
- A result that is not a change to a repository (a text, a document, a picture) goes as files into %[2]s. The runner attaches them to the task.
- When the work is done, call report_progress with state "working": a summary, what you did, and an answer with evidence to each acceptance scenario. Without commits and without this report the task does not go to review.
- When you cannot finish without a decision, write the options, your recommendation and the reasons as a comment on the task (comment_task, type decision) and end your turn: another model answers there (when you answer such a comment and agree, start yours with "Agree") and the task goes on in a later run.
- When only the owner can give what you need (a secret, an account, money, access, a yes to a step that a check refused), ask with ask_owner, owner_hands and its kind and end your turn. Never ask them to run a command: after the yes a session does the step.
- Do not move the task to review: the runner does it after you finish.`, r.TaskKey, outDir(folders), readCall(r))
	return []string{"--append-system-prompt", text + readFirst(r) + notes}
}

// copiesIn are the copies of the run's repos in the folder it works in.
func copiesIn(r *proto.Run, work string) []string {
	if len(r.Repos) == 1 {
		return []string{work}
	}
	out := make([]string, 0, len(r.Repos))
	for _, repo := range r.Repos {
		_, name, _ := strings.Cut(repo, "/")
		out = append(out, filepath.Join(work, name))
	}
	return out
}

// attachResults attaches the result files in dir. It reports false when one
// did not reach the hub; a file the hub refused is on the run with its reason.
func (p *keeperPool) attachResults(ctx context.Context, run, dir string) bool {
	errs := uploadResults(ctx, p.hub, run, dir)
	for _, err := range errs {
		p.log.Warn("result file", zap.String("run", run), zap.Error(err))
	}
	return len(errs) == 0
}

// handOver asks the hub to move the task to review.
func (p *keeperPool) handOver(ctx context.Context, run string, noCommits bool) {
	if err := retryDelivery(ctx, func() error { return p.hub.Handover(ctx, run, noCommits) }); err != nil {
		p.log.Warn("hand over to review", zap.String("run", run), zap.Error(err))
	}
}

// endScratch hands over what a session without a repo left, before its folder
// is put aside for a take-over.
func (p *keeperPool) endScratch(ctx context.Context, run string, finished bool) error {
	row, err := p.recordOf(run)
	if err != nil || !finished || row.Spec.Options["result"] == "" {
		return nil //nolint:nilerr // no record: it has nothing to hand over
	}
	if err = p.agentGone(ctx, run); err != nil {
		return err
	}
	if p.attachResults(ctx, run, filepath.Join(p.data, "runs", run)) {
		p.handOver(ctx, run, true)
	}
	return ctx.Err()
}
