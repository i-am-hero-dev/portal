package automerge

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"iamhero.dev/internal/prpolicy"
)

const (
	ciFile    = "on:\n  pull_request:\n    types: [labeled]\njobs:\n  e2e: {}\n  build: {}\n"
	otherFile = "on:\n  pull_request:\njobs:\n  docs: {}\n"
	namesake  = "on:\n  pull_request:\njobs:\n  build: {}\n"
)

func workflowPath(id int64) string { return fmt.Sprintf(".github/workflows/%d.yml", id) }

// workflowFiles are the files on the default branch: the workflow 1 is that of the label,
// unless the test says something else.
type workflowFiles struct {
	files   map[string]string
	atHead  map[string]string // where it differs from that
	fileErr error
	renamed map[string]string // the new path of a file, by its old one
	headErr error             // of a file at the head only
}

// Workflows has a file for each workflow that ran, too.
func (r *fakeRepo) Workflows(ctx context.Context) (map[string][]byte, error) {
	if r.fileErr != nil {
		return nil, r.fileErr
	}
	out := map[string][]byte{workflowPath(1): []byte(ciFile)}
	for i := range r.runs {
		if path := workflowPath(r.runs[i].Workflow); out[path] == nil {
			out[path] = []byte(otherFile)
		}
	}
	for path, body := range r.files {
		out[path] = []byte(body)
	}
	for old, path := range r.renamed {
		out[path] = out[old]
		delete(out, old)
	}
	return out, nil
}

func (r *fakeRepo) WorkflowFile(_ context.Context, path, sha string) ([]byte, error) {
	if err := cmp.Or(r.fileErr, r.headErr); err != nil {
		return nil, err
	}
	if body, ok := r.atHead[path]; ok && sha != "" {
		return []byte(body), nil
	}
	if body, ok := r.files[path]; ok {
		return []byte(body), nil
	}
	if path == workflowPath(1) {
		return []byte(ciFile), nil
	}
	return []byte(otherFile), nil
}

func TestNewRun_TheFileDecides(t *testing.T) {
	for name, body := range map[string]string{
		"there is none":             "",
		"it is no workflow":         "on: [",
		"neither, but it ran build": otherFile,
		"a label, without a build":  "on:\n  pull_request:\n    types: [labeled]\njobs:\n  e2e: {}\n",
	} {
		w, _ := cutCIWorld(t)
		w.gh.repo.files = map[string]string{workflowPath(1): body}
		assert.Equal(t, ActionBlock, w.run(t).Action, name)
		w.nothingStarted(t, name)
		require.Len(t, w.tasks.blockers, 1, name)
		assert.Contains(t, w.tasks.blockers[0], "is not clear", name)
	}
}

func TestNewRun_TheFileCannotBeRead(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.gh.repo.fileErr = errors.New("502")
	assert.Equal(t, Result{Action: ActionWait, Reason: logWait}, w.run(t))
	w.nothingStarted(t, "")
	w.gh.repo.fileErr = nil
	assert.Equal(t, rerunPutWait, w.run(t).Reason)
	w.onceByLabel(t, "")

	w, _ = cutCIWorld(t)
	w.gh.repo.fileErr, w.in.LastTry = errors.New("502"), true
	assert.Equal(t, ActionBlock, w.run(t).Action)
	w.nothingStarted(t, "")
}

// A green e2e of the next run does not make up for its build, and neither does the build of
// another workflow or pull request.
func TestNewRun_TheNextRunLacksTheCheck(t *testing.T) {
	for name, tc := range map[string]struct {
		skipped, ofB bool
		build        string // of the next run
		want         Action
	}{
		"skipped, another workflow":      {skipped: true, want: ActionBlock},
		"missing, another workflow":      {want: ActionBlock},
		"skipped, another pull request":  {skipped: true, ofB: true, want: ActionBlock},
		"missing, another pull request":  {ofB: true, want: ActionBlock},
		"green":                          {build: "success", want: ActionMerge},
		"green, and one of another pull": {build: "success", ofB: true, want: ActionMerge},
	} {
		w, _ := cutCIWorld(t)
		w.gh.repo.checks = w.gh.repo.checks[:1]
		first := w.job(100, "e2e", "cancelled", limitLog)
		first.Suite = 1
		w.gh.repo.checks = append(w.gh.repo.checks, first)
		w.addCheck(1, "build", "completed", "skipped", "")
		w.addCheck(200, "e2e", "completed", "success", "")
		if tc.skipped {
			w.addCheck(200, "build", "completed", "skipped", "")
		}
		if tc.build != "" {
			w.addCheck(200, "build", "completed", tc.build, "")
		}
		w.addCheck(300, "build", "completed", "success", "")
		w.otherWorkflow(300)
		if tc.ofB {
			w.gh.repo.runs[300] = WorkflowRun{Workflow: 1, Attempt: 1, Event: "pull_request", Status: "completed", Conclusion: "success", PullRequests: []PRNumber{{Number: 8}}}
		}
		for i := range w.gh.repo.checks[2:] {
			w.gh.repo.checks[2+i].StartedAt = first.CompletedAt
		}
		// The run is over, whatever its first check says.
		w.gh.repo.runs[200] = WorkflowRun{Workflow: 1, Attempt: 1, Event: "pull_request", Status: "completed", Conclusion: "success"}
		assert.Equal(t, tc.want, w.run(t).Action, name)
		assert.Equal(t, tc.want == ActionMerge, len(w.gh.repo.merges) == 1, name)
		w.nothingStarted(t, name)
	}
}

// Nobody can tell then which check a label starts.
func TestNewRun_TheRulesCannotBeUsed(t *testing.T) {
	for name, conclusion := range map[string]string{"a limit": "failure", "a cancel, with a green namesake": "cancelled"} {
		w, _ := cutCIWorld(t)
		w.gh.repo.rules, w.gh.repo.rulesErr = prpolicy.Policy{}, &prpolicy.CIError{Why: errors.New("line 1")}
		first := w.job(100, "build", conclusion, limitLog)
		first.Suite = 1
		w.gh.repo.checks[1] = first
		if conclusion == "cancelled" {
			w.addCheck(300, "build", "completed", "success", "")
			w.gh.repo.checks[2].StartedAt = first.CompletedAt
			w.otherWorkflow(300)
		}
		assert.Equal(t, ActionBlock, w.run(t).Action, name)
		w.nothingStarted(t, name)
		assert.Empty(t, w.gh.repo.merges, name)
		require.Len(t, w.tasks.blockers, 1, name)
		assert.Contains(t, w.tasks.blockers[0], "correct that file", name)
	}
}

// The workflow of another label was cut off, and that of the label has not run yet.
func TestNewRun_ANamesakeOfAnotherLabel(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.gh.repo.files = map[string]string{workflowPath(2): ciFile}
	w.gh.repo.runs[1] = WorkflowRun{Workflow: 2, Attempt: 1, Event: "pull_request", Status: "completed", Conclusion: "failure"}
	d := w.run(t)
	assert.Equal(t, ActionBlock, d.Action)
	assert.Contains(t, d.Reason, "labels start several workflows")
	w.nothingStarted(t, "")
}

// iamhero asked for a second run by the label, which is green. Then the workflow files cannot
// be read, or the file has another name.
func TestNewRun_TheFilesAfterTheSecondRun(t *testing.T) {
	second := func(keys ...string) *world {
		w, _ := cutCIWorld(t)
		w.reserves(keys...)
		assert.Equal(t, rerunPutWait, w.run(t).Reason)
		w.addCheck(300, "build", "completed", "success", "")
		return w
	}
	w := second("+a", "-a", "-a")
	w.gh.repo.fileErr = errors.New("github is down")
	assert.Equal(t, Result{Action: ActionWait, Reason: logWait}, w.run(t))
	assert.Empty(t, w.gh.repo.merges)
	w.gh.repo.fileErr = nil
	assert.Equal(t, ActionMerge, w.run(t).Action)

	w = second("+a", "-a")
	w.gh.repo.renamed = map[string]string{workflowPath(1): ".github/workflows/checks.yml"}
	assert.Equal(t, ActionMerge, w.run(t).Action, "one workflow with two names in time")
}

// Two second runs are not started while nobody knows which workflows a label starts.
func TestNewRun_TheFilesCannotBeReadAfterTheSecondRun(t *testing.T) {
	w, _ := cutCIWorld(t)
	w.reserves("+a", "-a")
	w.run(t)
	w.addCheck(300, "build", "completed", "failure", limitLog)
	w.gh.repo.fileErr = errors.New("github is down")
	assert.Equal(t, Result{Action: ActionWait, Reason: logWait}, w.run(t))
	w.onceByLabel(t, "")
}
