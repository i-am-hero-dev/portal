package automerge

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prpolicy"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// A pull request that changes a skill merges; CI, deploy and the repo's own list are left
// to a session; what limits the agents waits for the owner. The task says which.
func TestMerge_OwnerPathsWaitForTheOwner(t *testing.T) {
	rules := prpolicy.Policy{OwnerMerges: []string{"infra/", "scripts/deploy*"}}
	for name, tc := range map[string]struct {
		files []string
		left  string // to whom, "" when it merges
	}{
		"skills, commands, agents":      {[]string{".claude/skills/a/SKILL.md", ".claude/commands/b.md", ".claude/agents/c.md"}, ""},
		"ci":                            {[]string{".github/workflows/ci.yml"}, model.SessionMerges},
		"a deploy script":               {[]string{"scripts/deploy.sh"}, model.SessionMerges},
		"the project's folder":          {[]string{"infra/hosts.yml"}, model.SessionMerges},
		"git hooks":                     {[]string{".githooks/pre-push"}, model.OwnerMergesWait},
		"commit rules":                  {[]string{".git-dod.conf"}, model.OwnerMergesWait},
		"agent settings":                {[]string{".claude/settings.json"}, model.OwnerMergesWait},
		"codex settings":                {[]string{".codex/config.toml"}, model.OwnerMergesWait},
		"cursor settings":               {[]string{".cursor/rules/a.mdc"}, model.OwnerMergesWait},
		"gemini settings":               {[]string{".gemini/settings.json"}, model.OwnerMergesWait},
		"mcp servers":                   {[]string{".mcp.json"}, model.OwnerMergesWait},
		"code and codex settings":       {[]string{"a.go", ".codex/config.toml"}, model.OwnerMergesWait},
		"deploy and codex settings":     {[]string{"scripts/deploy.sh", ".codex/config.toml"}, model.OwnerMergesWait},
		"deploy and mcp servers":        {[]string{"scripts/deploy.sh", ".mcp.json"}, model.OwnerMergesWait},
		"agent hooks":                   {[]string{".claude/hooks/x.sh"}, model.OwnerMergesWait},
		"the list itself":               {[]string{prpolicy.Path}, model.OwnerMergesWait},
		"a skill and a deploy script":   {[]string{".claude/skills/a/SKILL.md", "scripts/deploy.sh"}, model.SessionMerges},
		"hooks in the project's folder": {[]string{"infra/hooks/stop.sh"}, model.OwnerMergesWait},
		"a deploy script and settings":  {[]string{"scripts/deploy.sh", ".claude/settings.json"}, model.OwnerMergesWait},
		"renamed out of a held folder":  {[]string{"docs/hosts.yml", "infra/hosts.yml"}, model.SessionMerges},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, taskmodel.StatusReview)
			w.gh.repo.rules = rules
			w.gh.repo.pr.Files, w.gh.repo.pr.ChangedFiles, w.gh.repo.pr.FileRecords = tc.files, len(tc.files), len(tc.files)
			res := w.run(t)
			if tc.left == "" {
				assert.Equal(t, ActionMerge, res.Action, res.Reason)
				return
			}
			assert.Equal(t, ActionBlock, res.Action)
			assert.Empty(t, w.gh.repo.merges)
			require.Len(t, w.tasks.comments, 1)
			assert.Contains(t, w.tasks.comments[0], "PR #7 not merged: "+tc.left+": ")
			assert.Empty(t, w.tasks.moves, "the work is not blamed")
		})
	}
}

func (v *verdictList) CodexWorked(context.Context, *taskmodel.Task) (bool, error) {
	return v.codex, nil
}

// The owner lets iamhero merge what tells agents how to work only after an ok of
// Codex: the ok of another model, which is enough for code, leaves it waiting.
func TestMerge_AgentTextsNeedAnOKOfCodex(t *testing.T) {
	skill, ok := ".claude/skills/a/SKILL.md", taskmodel.ReviewOK
	for name, tc := range map[string]struct {
		file string
		said func(v *verdictList)
		want Action
	}{
		"code, another model":  {"a.go", func(v *verdictList) { v.add(ok, sha1, claudeSession, actor.TypeAgent) }, ActionMerge},
		"skill, another model": {skill, func(v *verdictList) { v.add(ok, sha1, claudeSession, actor.TypeAgent) }, ActionWait},
		"skill, Codex":         {skill, func(v *verdictList) { v.add(ok, sha1, codexSession, actor.TypeAgent) }, ActionMerge},
		"skill, a person":      {skill, func(v *verdictList) { v.add(ok, sha1, "alice", actor.TypeUser) }, ActionWait},
		"skill Codex worked on, another model": {skill, func(v *verdictList) {
			v.codex = true
			v.add(ok, sha1, claudeSession, actor.TypeAgent)
		}, ActionMerge},
		"skill, Codex and then another model": {skill, func(v *verdictList) {
			v.add(ok, sha1, codexSession, actor.TypeAgent)
			v.add(ok, sha1, claudeSession, actor.TypeAgent)
		}, ActionMerge},
	} {
		t.Run(name, func(t *testing.T) {
			w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, "")
			tc.said(said)
			if tc.want == ActionWait {
				w.reserves("+a", "-a")
			}
			w.act.Reviews = headGate(t, said, nil, w.tasks.task.ID)
			w.gh.repo.pr.Files = []string{"b.go", tc.file}
			w.gh.repo.pr.ChangedFiles, w.gh.repo.pr.FileRecords = 2, 2
			res := w.run(t)
			assert.Equal(t, tc.want, res.Action, res.Reason)
			if tc.want == ActionWait {
				assert.Contains(t, res.Reason, "needs an ok of a Codex session")
				w.run(t)
				require.Len(t, w.tasks.comments, 1, "it is said, and once")
				assert.Contains(t, w.tasks.comments[0], "PR #7 not merged yet: it changes a skill")
				assert.False(t, said.list[0].Review.NoSecondOpinion, "it is a second opinion all the same")
			}
		})
	}
}

func TestMerge_RulesThatCannotBeUsedHoldAndUnreadableOnesAreReadAgain(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.gh.repo.rulesErr = fmt.Errorf("%w: line 2: required is given twice", prpolicy.ErrUnusable)
	res := w.run(t)
	assert.Equal(t, ActionBlock, res.Action)
	assert.Contains(t, res.Reason, "line 2: required is given twice")

	w = newWorld(t, taskmodel.StatusReview)
	w.gh.repo.rulesErr = errors.New("502")
	_, err := w.act.Run(t.Context(), w.in)
	require.True(t, IsUnreadable(err), "%v", err)
	assert.Empty(t, w.gh.repo.merges)
	assert.Empty(t, w.tasks.comments, "a failed read is no verdict")
}

// The owner puts a path on the list while the merge is being prepared.
func TestMerge_TheListGrowsBeforeTheMerge(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.gh.repo.pr.Files, w.gh.repo.pr.ChangedFiles = []string{"infra/a"}, 1
	w.gh.repo.listing = func() { w.gh.repo.rules.OwnerMerges = []string{"infra/"} }
	assert.Equal(t, ActionWait, w.run(t).Action)
	assert.Empty(t, w.gh.repo.merges)
	assert.Equal(t, ActionBlock, w.run(t).Action)
}

// The head stays the same, and what it would merge does not.
func TestMerge_AnotherChangeAtTheSameHeadIsJudgedAgain(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(p *PRState)
		then   Action // what the next look says
	}{
		"nothing changed":             {func(*PRState) {}, ActionMerge},
		"the base moved":              {func(p *PRState) { p.BaseSHA = sha2 }, ActionMerge},
		"another file, a skill":       {func(p *PRState) { p.Files = []string{"a.go", ".claude/skills/a/SKILL.md"} }, ActionMerge},
		"a page came short":           {func(p *PRState) { p.Files, p.FileRecords = []string{"a.go"}, 1 }, ActionBlock},
		"more files than are listed":  {func(p *PRState) { p.Files, p.FileRecords, p.ChangedFiles = nil, 0, MaxPRFiles+1 }, ActionBlock},
		"another branch, same commit": {func(p *PRState) { p.HeadRef = "feature/x" }, ActionBlock},
		"another base branch":         {func(p *PRState) { p.BaseRef = "release" }, ActionBlock},
		"the repo was renamed":        {func(p *PRState) { p.BaseRepo = "alice/other" }, ActionBlock},
		"the head is in a fork":       {func(p *PRState) { p.HeadRepo = "bob/portal" }, ActionBlock},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, taskmodel.StatusReview)
			pr := &w.gh.repo.pr
			pr.Files, pr.ChangedFiles, pr.FileRecords, pr.BaseSHA = []string{"a.go", "b.go"}, 2, 2, sha1
			w.gh.repo.listing = func() { w.gh.repo.listing = nil; tc.change(pr) }
			if name != "nothing changed" {
				res := w.run(t)
				require.Equal(t, ActionWait, res.Action, res.Reason)
				require.Contains(t, res.Reason, movedWait)
				require.Empty(t, w.gh.repo.merges)
				require.Nil(t, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1), "no merge is said to be going on")
			}
			res := w.run(t)
			assert.Equal(t, tc.then, res.Action, res.Reason)
		})
	}
}

func TestEvaluateRemote_CountsRecordsUpToTheLimit(t *testing.T) {
	for n, want := range map[int]Action{100: ActionMerge, 101: ActionMerge, 300: ActionMerge, 301: ActionBlock} {
		f, pr := okFacts(), okPR()
		pr.ChangedFiles, pr.FileRecords = n, n
		pr.Files = make([]string, n+1) // a rename has two names
		for i := range pr.Files {
			pr.Files[i] = fmt.Sprintf("f%d.go", i)
		}
		assert.Equal(t, want, EvaluateRemote(&f, &pr, okChecks(), 2).Action, n)
	}
}
