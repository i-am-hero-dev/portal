package automerge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"iamhero.dev/internal/release/joblog"
)

// cutWords are the errors that GitHub itself writes into the log of a job that it ended.
var cutWords = regexp.MustCompile(`^(The action '.*' has timed out after \d+ minutes\.?|The job .*has exceeded the maximum execution time of .*|The operation was canceled\.?|The runner has received a shutdown signal\..*)$`)

// cutOff reads the log of a red check. It runs again when nothing failed in it but the job
// itself, by a limit or a cancel (why), or when it ended before the tests (step). Without a
// log the conclusion has to say so.
func (a *Activity) cutOff(ctx context.Context, repo Repo, c *Check) (why, step string, again bool, err error) {
	if c.AppID != GitHubActionsAppID || c.ID == 0 || c.Conclusion != "failure" && !c.endedFromOutside() {
		return "", "", false, nil // only a job of GitHub Actions has a log, and can be run again
	}
	body, err := repo.JobLog(ctx, c.ID)
	late := errors.Is(err, ErrLogMissing) && !a.now().Before(c.CompletedAt.Add(logGrace))
	if errors.Is(err, ErrNoLog) || late && c.endedFromOutside() {
		return "it ended as " + c.Conclusion, "", c.endedFromOutside(), nil
	}
	if err != nil {
		return "", "", false, fmt.Errorf("read the log of check %s: %w", c.Name, err)
	}
	defer body.Close() //nolint:errcheck // read-only body
	part := &io.LimitedReader{R: body, N: maxLog}
	found, err := joblog.Parse(part)
	if err != nil {
		return "", "", false, fmt.Errorf("read the log of check %s: %w", c.Name, err)
	}
	if part.N == 0 || found.More > 0 {
		return "", "", false, nil
	}
	byTheJob := true
	for i := range found.Failures {
		p := &found.Failures[i]
		if p.Test != joblog.TheJob {
			return "", "", false, nil // a test, a spec or the compiler
		}
		byTheJob = byTheJob && cutWords.MatchString(p.Error)
	}
	switch {
	case byTheJob && len(found.Failures) > 0:
		return strings.TrimSuffix(found.Failures[0].Error, "."), "", true, nil
	case c.Conclusion == "failure" && setupStep(found.Step):
		return "", found.Step, true, nil
	case len(found.Failures) == 0:
		return "it ended as " + c.Conclusion, "", c.endedFromOutside(), nil
	}
	return "", "", false, nil
}

// endedFromOutside: GitHub says itself that the job did not end by its own.
func (c *Check) endedFromOutside() bool {
	return c.Conclusion == conclusionCancelled || c.Conclusion == "timed_out"
}
