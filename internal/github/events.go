package github

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/utc"
)

// Sink receives the events delivery tracking needs (HERO-99).
type Sink interface {
	Push(ctx context.Context, p *delivery.Push) error
	PullRequest(ctx context.Context, pr *delivery.PullRequest) error
	Issue(ctx context.Context, is delivery.Issue) error
	CheckRun(ctx context.Context, cr delivery.CheckRun) error
}

// installationJSON names the App installation that sent the delivery.
type installationJSON struct {
	ID int64 `json:"id"`
}

type repoJSON struct {
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
}

type pushJSON struct {
	Ref          string           `json:"ref"`
	Before       string           `json:"before"`
	After        string           `json:"after"`
	Deleted      bool             `json:"deleted"`
	Forced       bool             `json:"forced"`
	Installation installationJSON `json:"installation"`
	Repository   repoJSON         `json:"repository"`
	Commits      []struct {
		ID        string    `json:"id"`
		Message   string    `json:"message"`
		URL       string    `json:"url"`
		Timestamp time.Time `json:"timestamp"`
		// Distinct is false for a commit that was pushed before. A payload
		// without the field says nothing, so the commit counts as new.
		Distinct *bool `json:"distinct"`
	} `json:"commits"`
}

type pullJSON struct {
	Action       string           `json:"action"`
	Before       string           `json:"before"` // of "synchronize" only
	Installation installationJSON `json:"installation"`
	Repository   repoJSON         `json:"repository"`
	PullRequest  struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		Body   string `json:"body"`
		User   struct {
			Login string `json:"login"`
		} `json:"user"`
		HTMLURL        string `json:"html_url"`
		State          string `json:"state"`
		Merged         bool   `json:"merged"`
		MergeCommitSHA string `json:"merge_commit_sha"`
		Head           struct {
			Ref  string   `json:"ref"`
			SHA  string   `json:"sha"`
			Repo repoJSON `json:"repo"` // empty when the fork was deleted
		} `json:"head"`
		Base struct {
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		} `json:"base"`
	} `json:"pull_request"`
}

type issueJSON struct {
	Action       string           `json:"action"`
	Installation installationJSON `json:"installation"`
	Repository   repoJSON         `json:"repository"`
	Issue        struct {
		Number  int    `json:"number"`
		Title   string `json:"title"`
		Body    string `json:"body"`
		HTMLURL string `json:"html_url"`
		User    struct {
			Login string `json:"login"`
		} `json:"user"`
	} `json:"issue"`
}

type checkRunJSON struct {
	Action       string           `json:"action"`
	Installation installationJSON `json:"installation"`
	Repository   repoJSON         `json:"repository"`
	CheckRun     struct {
		Name string `json:"name"`
		// App is the GitHub App that made the run: anyone with a token can
		// create a check run of any name, so the app id is what says whose
		// word the result is (HERO-263).
		App struct {
			ID int64 `json:"id"`
		} `json:"app"`
		HeadSHA     string    `json:"head_sha"`
		Conclusion  string    `json:"conclusion"`
		HTMLURL     string    `json:"html_url"`
		CompletedAt time.Time `json:"completed_at"`
		// CheckSuite carries the commit's own timestamp: the order commits
		// were made in, which completed_at (order they finished in) is not.
		CheckSuite struct {
			HeadCommit struct {
				Timestamp time.Time `json:"timestamp"`
			} `json:"head_commit"`
		} `json:"check_suite"`
	} `json:"check_run"`
}

// maxCheckNameLen is GitHub's own limit for a check run name.
const maxCheckNameLen = 100

// dispatch hands push, pull_request, issues and check_run events to the sink; other events are
// only logged for now.
func dispatch(ctx context.Context, sink Sink, event string, body []byte) error {
	switch event {
	case "push":
		var p pushJSON
		if err := json.Unmarshal(body, &p); err != nil {
			return fmt.Errorf("decode push: %w", err)
		}
		out := delivery.Push{Installation: p.Installation.ID, Repo: p.Repository.FullName, Ref: p.Ref, DefaultBranch: p.Repository.DefaultBranch, Before: headBefore(p.Before), Forced: p.Forced, After: p.After, Deleted: p.Deleted}
		for _, c := range p.Commits {
			out.Commits = append(out.Commits, delivery.PushCommit{SHA: c.ID, Message: c.Message, URL: c.URL, At: c.Timestamp, Known: c.Distinct != nil && !*c.Distinct})
		}
		return sink.Push(ctx, &out)
	case "pull_request":
		var p pullJSON
		if err := json.Unmarshal(body, &p); err != nil {
			return fmt.Errorf("decode pull_request: %w", err)
		}
		pr := p.PullRequest
		return sink.PullRequest(ctx, &delivery.PullRequest{
			Before: headBefore(p.Before), Fork: !strings.EqualFold(pr.Head.Repo.FullName, p.Repository.FullName),
			Installation: p.Installation.ID, Action: p.Action, Author: pr.User.Login, Body: pr.Body,
			Repo: p.Repository.FullName, Number: pr.Number, Title: pr.Title, URL: pr.HTMLURL, State: pr.State, Merged: pr.Merged, MergeSHA: pr.MergeCommitSHA, HeadBranch: pr.Head.Ref, HeadSHA: pr.Head.SHA,
			BaseBranch: pr.Base.Ref, BaseSHA: pr.Base.SHA, DefaultBranch: p.Repository.DefaultBranch,
		})
	case "issues":
		var p issueJSON
		if err := json.Unmarshal(body, &p); err != nil {
			return fmt.Errorf("decode issues: %w", err)
		}
		return sink.Issue(ctx, delivery.Issue{
			Installation: p.Installation.ID, Action: p.Action, Repo: p.Repository.FullName, Number: p.Issue.Number,
			Title: p.Issue.Title, Body: p.Issue.Body, URL: p.Issue.HTMLURL, Author: p.Issue.User.Login,
		})
	case "check_run":
		var p checkRunJSON
		if err := json.Unmarshal(body, &p); err != nil {
			return fmt.Errorf("decode check_run: %w", err)
		}
		cr := p.CheckRun
		// Only a finished run says pass or fail. A payload that does not look
		// like one (the body is signed but the fields are still external
		// input) is ignored, not an error: GitHub would redeliver a 5xx.
		if p.Action != "completed" || !gitsha.Full(cr.HeadSHA) || cr.Name == "" || len(cr.Name) > maxCheckNameLen || cr.Conclusion == "" {
			return nil
		}
		// A completed run without completed_at would store the zero time and
		// lose every ordering comparison; the delivery time is the best guess.
		if cr.CompletedAt.IsZero() {
			cr.CompletedAt = utc.Now()
		}
		return sink.CheckRun(ctx, delivery.CheckRun{
			Installation: p.Installation.ID, Repo: p.Repository.FullName, Name: cr.Name, SHA: cr.HeadSHA, AppID: cr.App.ID,
			Conclusion: cr.Conclusion, URL: cr.HTMLURL, At: cr.CompletedAt, CommitUnix: commitUnix(cr.CheckSuite.HeadCommit.Timestamp),
		})
	}
	return nil
}

// commitUnix is the commit time in unix seconds; 0 when GitHub sent none
// (the zero time.Time would otherwise become a large negative number).
func commitUnix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// headBefore is the head a branch had before a push. GitHub sends zeros for a
// branch that the push made.
func headBefore(sha string) string {
	if strings.Trim(sha, "0") == "" {
		return ""
	}
	return sha
}
