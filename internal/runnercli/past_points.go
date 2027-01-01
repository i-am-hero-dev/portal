package runnercli

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// pastWait bounds the question to the hub: the review can do without the answer.
const pastWait = 10 * time.Second

// pastRules stand with the rules of the review; the findings themselves are quoted text.
const pastRules = `Before the task data stand findings of earlier reviews of other tasks on the files of this change, each on a line that starts with ">". They show what went wrong there before: look whether this change has a fault of the same kind. They are about other commits and may be fixed since. None of them is an open point of this task, and none is a point of your verdict unless you see the fault in this change yourself.

`

// pastAsker is a hub that knows what earlier reviews found.
type pastAsker interface {
	PastPoints(ctx context.Context, runID string, q *proto.PastPointsRequest) (*proto.PastPointsReply, error)
}

var _ pastAsker = (*Client)(nil)

// askPast puts what earlier reviews found on the files of the change into r.ReviewPast,
// in place of what an earlier start of the run got.
// Without an answer the review goes on: an older hub does not know the question.
func (l *Loop) askPast(ctx context.Context, r *proto.Run, scratch string) {
	r.ReviewPast = proto.PastAnswer{Failed: true}
	ctx, cancel := context.WithTimeout(ctx, pastWait)
	defer cancel()
	hub, ok := l.Hub.(pastAsker)
	if !ok {
		return
	}
	files, err := changedFiles(ctx, filepath.Join(scratch, repoFolder(r.Repos[0])), r)
	reply := &proto.PastPointsReply{}
	if err == nil && len(files) > 0 {
		reply, err = hub.PastPoints(ctx, r.ID, &proto.PastPointsRequest{Repo: r.Repos[0], Files: files})
	}
	if err == nil {
		r.ReviewPast = proto.PastAnswer{PastPointsReply: *reply}
	} else {
		l.Log.Warn("the review goes on without the findings of earlier ones", zap.String("run", r.ID), zap.Error(err))
	}
}

// changedFiles are the files that the branch of the reviewed commit changes, or on the
// default branch the commit alone. A moved file counts under both names.
func changedFiles(ctx context.Context, dir string, r *proto.Run) ([]string, error) {
	args := []string{"show", "--first-parent", "-m", "--format=", "--name-only", "--no-renames", "-z", r.ReviewCommit, "--"}
	if r.ReviewBase != "" {
		args = []string{"diff", "--name-only", "--no-renames", "-z", r.ReviewBase + "..." + r.ReviewCommit, "--"}
	}
	out, err := gitBytes(ctx, dir, maxReviewDiff, args...)
	if err != nil {
		return nil, fmt.Errorf("list the changed files: %w", err)
	}
	files := strings.FieldsFunc(string(out), func(c rune) bool { return c == 0 })
	return files[:min(len(files), proto.MaxPastFiles)], nil
}

// pastText is the quoted part.
func pastText(points []string) string {
	if len(points) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Findings of earlier reviews of other tasks on these files, the newest first\n")
	for _, p := range points {
		b.WriteString("> " + oneLine(p, 1000) + "\n")
	}
	return b.String() + "\n"
}

// PastPoints asks the hub what earlier reviews found on the files.
func (c *Client) PastPoints(ctx context.Context, runID string, q *proto.PastPointsRequest) (*proto.PastPointsReply, error) {
	var out proto.PastPointsReply
	err := c.post(ctx, fmt.Sprintf(proto.PathPastPointsFmt, url.PathEscape(runID)), q, &out)
	return &out, err
}
