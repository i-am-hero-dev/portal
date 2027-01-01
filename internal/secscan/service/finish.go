package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
	walmodel "iamhero.dev/internal/wal/model"
	"iamhero.dev/pkg/errx"
)

// Finish stores how the scan ended, and then reports it once in the state log. A scan
// whose result is refused gets no report. A step that is repeated reports what an earlier
// try stored: a person may have passed a problem since, or turned the scan off.
func (s *Scanner) Finish(ctx context.Context, projectID bson.ObjectID, r *model.Result) error {
	r.EndedAt = s.Now()
	byRepo := func(a, b model.Problem) int { return strings.Compare(a.Repo, b.Repo) }
	slices.SortFunc(r.Problems, byRepo)
	if r.Read != nil {
		slices.SortFunc(r.Read.Problems, byRepo)
	}
	accepted, stored, err := s.Store.Finish(ctx, projectID, r)
	if err != nil {
		return err
	}
	if stored {
		s.Changed(ctx, projectID)
	}
	if accepted == nil {
		return nil
	}
	err = s.Reports.Add(ctx, projectID, report(projectID, accepted, s.PageURL(projectID)))
	if xe := (*errx.Error)(nil); errors.As(err, &xe) && xe.Kind() == errx.KindNotFound {
		return nil // the project was deleted
	}
	if err != nil {
		return fmt.Errorf("report the scan: %w", err)
	}
	return nil
}

// report says how a scan with fixed rules ended: numbers, and the repos that were not
// read in full. It names no file and quotes no line.
func report(projectID bson.ObjectID, r *model.Result, page string) *secscan.Report {
	state := "complete"
	if len(r.Problems) > 0 {
		state = "not complete"
	}
	head := fmt.Sprintf("The scan with fixed rules was %s.\n\n- repos: %d, not read in full: %d\n- commits read: %d\n- findings: %d",
		state, r.Repos, len(r.Problems), r.Commits, r.Found)
	return &secscan.Report{
		// The workflow keeps StartedAt over its retries, MongoDB its milliseconds.
		Key:   fmt.Sprintf("secscan:%s:%d", projectID.Hex(), r.StartedAt.UnixMilli()),
		Title: fmt.Sprintf("Security scan: %s, findings: %d", state, r.Found),
		Body:  body(head, r.Problems, "\n\n[Project page]("+page+")"),
	}
}

// body puts as many whole lines of the problems between head and tail as an entry can
// hold, and says how many are left out.
func body(head string, problems []model.Problem, tail string) string {
	if len(problems) == 0 {
		return head + tail
	}
	head += "\n\nNot read in full:"
	lines := make([]string, len(problems))
	size := utf8.RuneCountInString(head + tail)
	for i := range problems {
		lines[i] = "\n- " + problems[i].Repo + ": " + problems[i].Why
		size += utf8.RuneCountInString(lines[i])
	}
	n, more := len(lines), ""
	for n > 0 && size+utf8.RuneCountInString(more) > walmodel.MaxBody {
		n--
		size -= utf8.RuneCountInString(lines[n])
		more = fmt.Sprintf("\n- and %d more, see the project page", len(lines)-n)
	}
	return head + strings.Join(lines[:n], "") + more + tail
}
