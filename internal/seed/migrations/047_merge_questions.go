package migrations

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/seed"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// The wordings are a closed list, those that such questions had. Whatever else a field says
// may be a decision of its own, and a merge must not answer that: the question stays open.
var (
	// mergeAsked is a whole field that asks to merge: "Merge of acme/app PR #12 (changes the
	// rules file)", "Please merge PR #12?", "Merge acme/app#12", "Please merge PR #12
	// (DEMO-1). It has an ok review and green checks."
	mergeAsked = regexp.MustCompile(`^(?i:please )?(?i:merge)(?: of)?(?: ([A-Za-z0-9._-]+/[A-Za-z0-9._-]+))?(?i: PR| pull request)? ?#([1-9][0-9]{0,8})` +
		`[?.!]?(?: \((?:[A-Z][A-Z0-9]*-[0-9]+|changes ` + changed + `(?:, which agents may not merge)?)\))?[?.!]?(?: ` + itsState + `)?$`)
	// restates is the request without a number, or only the state, next to a request.
	restates = regexp.MustCompile(`^(?:May (?:it|this) be merged\?|(?i:the merge)[.?]?|` + itsState + `)$`)
	// anAccess is what the owner had to give for the merge: "repository access".
	anAccess  = regexp.MustCompile(`^(?i:(?:merge|write|admin|repo|repository|github) )*(?i:access|rights?|permissions?)[.!]?$`)
	anyNumber = regexp.MustCompile(`#[0-9]+`)
	aRepo     = regexp.MustCompile(`([A-Za-z0-9._-]+/[A-Za-z0-9._-]+)(?i: PR| pull request)? ?#`) // a repo named anywhere
)

const (
	changed  = `(?:the )?[A-Za-z0-9_./*-]+(?: files?)?`
	itsState = `(?:It|The PR|The pull request) has an ok(?: review)?(?: and green checks)?(?:, but it changes ` + changed + `, so (?:iamhero leaves the merge to you|the merge is yours))?\.?`
)

// asked is the pull request of the record that an old question asks to merge, nil when that
// is not plain. One field has to be the request, and the other one a request for the same
// or nothing that needs an answer, for the merge ends the whole question.
func asked(q *model.Question, rec *deliverymodel.Delivery) *model.PullRef {
	if len(q.Commits) > 0 || q.Publish != nil || q.Ref != "" || q.Gap != "" {
		return nil // its answer also approves commits, publishes a version or settles a finding
	}
	number, repo := "", ""
	for _, field := range []string{q.OwnerHands, q.Text} {
		field = strings.TrimSpace(field)
		if m := mergeAsked.FindStringSubmatch(field); m != nil {
			number, repo = m[2], cmp.Or(repo, m[1])
		} else if field != "" && field != "?" && !anAccess.MatchString(field) && !restates.MatchString(field) {
			return nil
		}
	}
	said := q.OwnerHands + " " + q.Text + " " + q.Recommended
	if number == "" || slices.ContainsFunc(anyNumber.FindAllString(said, -1), func(n string) bool { return n != "#"+number }) {
		return nil
	}
	var found *model.PullRef
	for i := range rec.PRs {
		p := &rec.PRs[i]
		if p.Fork || strconv.Itoa(p.Number) != number || repo != "" && !strings.EqualFold(p.Repo, repo) {
			continue
		}
		if found != nil {
			return nil
		}
		found = &model.PullRef{Repo: p.Repo, Number: p.Number}
	}
	// Also next to a request without a repo: "Merge PR #12" and "acme/web#12" are two.
	if found != nil && slices.ContainsFunc(aRepo.FindAllStringSubmatch(said, -1), func(m []string) bool { return !strings.EqualFold(m[1], found.Repo) }) {
		return nil
	}
	return found
}

// MergeQuestions ties the open questions that ask for a merge to their pull request, so
// that the merge ends them. Only a pull request that the record of the task has is taken.
func MergeQuestions(session *mg.Session, log *zap.Logger) seed.Migration {
	return seed.Migration{
		Version:     47,
		Description: "open questions that ask for a merge get their pull request",
		Up: func(ctx context.Context) error {
			tasks := session.Collection("tasks")
			cur, err := tasks.Find(ctx, bson.D{{Key: "questions", Value: bson.D{{Key: "$elemMatch", Value: bson.D{
				{Key: "answeredAt", Value: nil}, {Key: "mergePR", Value: nil},
			}}}}})
			if err != nil {
				return fmt.Errorf("find the open questions: %w", err)
			}
			var list []model.Task
			if err = cur.All(ctx, &list); err != nil {
				return fmt.Errorf("read the open questions: %w", err)
			}
			tied := 0
			for i := range list {
				n, err := tieMergeQuestions(ctx, session, &list[i])
				if err != nil {
					return fmt.Errorf("questions of %s: %w", list[i].Key, err)
				}
				tied += n
			}
			log.Info("questions tied to the pull request they ask to merge", zap.Int("questions", tied))
			return nil
		},
	}
}

func tieMergeQuestions(ctx context.Context, session *mg.Session, t *model.Task) (int, error) {
	var records []deliverymodel.Delivery
	cur, err := session.Collection("task_deliveries").Find(ctx, bson.D{{Key: "tenantID", Value: t.TenantID}, {Key: "taskID", Value: t.ID}})
	if err != nil {
		return 0, fmt.Errorf("find the delivery: %w", err)
	}
	if err = cur.All(ctx, &records); err != nil {
		return 0, fmt.Errorf("read the delivery: %w", err)
	}
	tied := 0
	for i := range t.Questions {
		q := &t.Questions[i]
		if !q.Open() || q.MergePR != nil || len(records) == 0 {
			continue
		}
		pr := asked(q, &records[0])
		if pr == nil {
			continue
		}
		res, err := session.Collection("tasks").UpdateOne(ctx,
			bson.D{{Key: "_id", Value: t.ID}, {Key: "questions", Value: bson.D{{Key: "$elemMatch", Value: bson.D{{Key: "id", Value: q.ID}, {Key: "answeredAt", Value: nil}, {Key: "mergePR", Value: nil}}}}}},
			bson.D{{Key: "$set", Value: bson.D{{Key: "questions.$.mergePR", Value: *pr}}}})
		if err != nil {
			return tied, fmt.Errorf("tie %s: %w", q.ID, err)
		}
		tied += int(res.ModifiedCount)
	}
	return tied, nil
}
