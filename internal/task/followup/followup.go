// Package followup keeps the findings of a review that do not send the task back.
package followup

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

const creatorID = model.FollowUpCreator

// maxTitle is what a task title may have.
const maxTitle = 200

// tasks is the part of task.Service that is needed.
type tasks interface {
	Create(ctx context.Context, input *task.CreateInput) (*model.Task, error)
	GetByID(ctx context.Context, id string) (*model.Task, error)
	Update(ctx context.Context, id string, input *task.UpdateInput) (*model.Task, error)
}

// links finds the tasks that share a link.
type links interface {
	ListByLink(ctx context.Context, key string) ([]*model.Task, error)
	// ListByFiledPoints finds the tasks that hold one of the keys, newest first, also those
	// that are closed, cancelled or deleted.
	ListByFiledPoints(ctx context.Context, keys []string) ([]*model.Task, error)
}

// Lock runs work for one key at a time, across all processes of the app.
type Lock interface {
	Do(ctx context.Context, key string, work func(context.Context) error) error
}

// Service collects the findings about one task in one new task.
type Service struct {
	records Records
	tasks   tasks
	links   links
	lock    Lock
	baseURL string
}

// New creates the service. baseURL is the public URL of the app.
func New(t tasks, l links, lock Lock, baseURL string) *Service {
	return &Service{tasks: t, links: l, lock: lock, baseURL: strings.TrimRight(baseURL, "/")}
}

// File writes the findings of a review of t at commit sha ("" when not known) into
// the task that collects them, and returns its key. That task is created when there
// is none, or when it is done or cancelled.
// It has the link to t and stands beside it, under the same parent: as a
// subtask of t it would keep t open.
// A finding that it has already is not added again, so File can be repeated. Reviews
// of one task are filed one after the other, or two would each create a task.
func (s *Service) File(ctx context.Context, t *model.Task, sha string, points []model.ReviewPoint) (string, error) {
	return s.FileVerdict(ctx, t, "", sha, points)
}

// FileVerdict is File for a verdict that has an identity of its own, the same one each time
// it is filed. The task that collects a finding remembers whose it is, so a verdict filed
// again finds it there whatever became of that task: claimed, closed, cancelled or
// deleted. That task is then left as it is. verdict "" is File.
// The findings about a task that collects findings are filed nowhere and the key is "":
// they stay in their review, or one task would follow another without end.
func (s *Service) FileVerdict(ctx context.Context, t *model.Task, verdict, sha string, points []model.ReviewPoint) (string, error) {
	if t.CollectsFindings() {
		return "", nil
	}
	key := ""
	err := s.lock.Do(ctx, t.ID.Hex(), func(ctx context.Context) error {
		var fileErr error
		if s.records != nil && len(points) > 0 {
			key, fileErr = s.indexed(ctx, t, verdict, sha, points)
		} else {
			key, fileErr = s.collect(ctx, t, verdict, sha, points)
		}
		return fileErr
	})
	return key, err
}

func (s *Service) collect(ctx context.Context, t *model.Task, verdict, sha string, points []model.ReviewPoint) (string, error) {
	ctx = actor.Set(ctx, actor.Actor{ID: creatorID, Type: actor.TypeSystem, Name: "iamhero"})
	points, holder, err := s.unfiled(ctx, verdict, points)
	if err != nil {
		return "", err
	}
	if len(points) == 0 && holder != "" {
		return holder, nil
	}
	return s.write(ctx, t, sha, points, filedKeys(verdict, points))
}

func (s *Service) write(ctx context.Context, t *model.Task, sha string, points []model.ReviewPoint, keys []string) (string, error) {
	ctx = actor.Set(ctx, actor.Actor{ID: creatorID, Type: actor.TypeSystem, Name: "iamhero"})
	page := s.baseURL + "/t/" + url.PathEscape(t.Key)
	found, err := s.links.ListByLink(ctx, model.LinkKey(page))
	if err != nil {
		return "", fmt.Errorf("find the follow-up task of %s: %w", t.Key, err)
	}
	for _, f := range found {
		if protected(ctx, f.Key) || !open(f, t) {
			continue
		}
		added := false
		got, addErr := task.UpdateCompared(ctx, s.tasks, f.ID.Hex(), func(now *model.Task) (*task.UpdateInput, error) {
			if added = !protected(ctx, now.Key) && open(now, t); !added {
				return nil, nil //nolint:nilnil // somebody closed it meanwhile
			}
			if s.records != nil && slices.ContainsFunc(keys, func(k string) bool { return slices.Contains(now.FiledPoints, k) }) {
				return nil, errx.Conflict("finding was filed concurrently")
			}
			more := section(sha, missing(points, now.Description))
			if more == "" && len(keys) == 0 {
				return nil, nil //nolint:nilnil // it has them all
			}
			text := now.Description
			if more != "" {
				text += "\n\n" + more
			}
			return &task.UpdateInput{Description: &text, FiledPoints: keys}, nil
		})
		if addErr != nil {
			return "", fmt.Errorf("add the findings to %s: %w", f.Key, addErr)
		}
		if added {
			return got.Key, nil
		}
	}
	parent, err := s.openParent(ctx, t)
	if err != nil {
		return "", err
	}
	created, err := s.tasks.Create(ctx, &task.CreateInput{
		ProjectID: t.ProjectID.Hex(), ParentTaskID: parent, Title: followUpTitle(t.Title, t.Key), Type: model.TypeBug, Priority: model.PriorityLow,
		Description: "Reviews of " + t.Key + " found this after its first round. None of it is a blocker or a fault of the last fix, so it did not send the task back. iamhero collects such findings of one task here; reviewers wrote them, check each before you fix it. A finding whose test scenario is not on this task has its text in the reviews of " + t.Key + ".\n\n" + section(sha, missing(points, "")),
		Links:       []model.Link{{Title: t.Key, URL: page, Note: "the task that was reviewed"}},
		Code:        task.ByCode{FiledPoints: keys},
	})
	if err != nil {
		return "", fmt.Errorf("create the follow-up task of %s: %w", t.Key, err)
	}
	return created.Key, nil
}

// openParent is the id of the parent of t, "" when it has none, or one that is gone or
// closed: a task under a closed one would be found by nobody.
func (s *Service) openParent(ctx context.Context, t *model.Task) (string, error) {
	if t.ParentTaskID == nil {
		return "", nil
	}
	p, err := s.tasks.GetByID(ctx, t.ParentTaskID.Hex())
	if errors.Is(err, task.ErrTaskNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the parent of %s: %w", t.Key, err)
	}
	if model.IsClosed(p.Status) {
		return "", nil
	}
	return p.ID.Hex(), nil
}

// open: f collects findings about t and is not closed, whoever works on it.
func open(f, t *model.Task) bool {
	return f.CollectsFindings() && f.ProjectID == t.ProjectID && !model.IsClosed(f.Status) && f.DeletedAt == nil
}

// missing returns the points that text does not have, each once.
func missing(points []model.ReviewPoint, text string) []model.ReviewPoint {
	text += "\n"
	var out []model.ReviewPoint
	for i := range points {
		if l := line(&points[i]); !strings.Contains(text, l) {
			out, text = append(out, points[i]), text+l
		}
	}
	return out
}

func section(sha string, points []model.ReviewPoint) string {
	if len(points) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("**From a review")
	if sha != "" {
		b.WriteString(" of commit " + sha)
	}
	b.WriteString("**\n")
	for i := range points {
		b.WriteString(line(&points[i]))
	}
	return strings.TrimSpace(b.String())
}

// line is one finding as a list item, on one line.
func line(p *model.ReviewPoint) string {
	return "- " + strings.Join(strings.Fields(p.Text()), " ") + "\n"
}
