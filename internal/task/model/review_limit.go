package model

import (
	"crypto/sha256"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
)

// MaxBacksADay is how many times the reviews of a day may send a task back before two
// models decide how it goes on. Each back costs a review, and by then a new one mostly
// finds something new and seldom ends the work.
const MaxBacksADay = 4

// limitDay is the day of the limit: the last 24 hours, so that midnight forgets nothing.
const limitDay = 24 * time.Hour

// ReviewLimitAuthor is who asks for that decision: iamhero itself. It speaks as an
// agent, because only a comment of an agent waits for the word of the other model.
const ReviewLimitAuthor = "iamhero-review-limit"

// LimitedBacks returns the backs of the 24 hours before now, the oldest first, when no
// further review of the task may start: there are MaxBacksADay or more, on any commit and
// from any reviewer, and the question that followed the newest back (ask, nil when nobody
// asked yet) is not settled. Otherwise nil. An ok does not lift it: a check or a second
// reviewer gives one beside a back. A decision allows one more round: the next back on
// other work needs another, see asksAbout. comments are those of the task, the oldest first, and questions stand in for
// the ones of the task.
func (*Task) LimitedBacks(comments []*Comment, questions []Question, now time.Time) (backs []*Comment, ask *Comment) {
	since := now.Add(-limitDay)
	var before []*Review // the backs so far
	var asked []*Review  // those that ask was written about
	written := questionsByBack(comments)
	for _, c := range comments {
		if c.DeletedAt != nil || c.MergedFrom != "" {
			continue
		}
		if isLimitQuestion(c) && !written.bound[c.ID] { // of no back that is known
			ask, asked = c, before
		}
		r := c.Review
		if r == nil || r.Late || r.roundID() == "" || r.Verdict != ReviewBack {
			continue
		}
		if !asksAbout(asked, r) {
			ask = nil
		}
		if before = append(before, r); c.CreatedAt.After(since) {
			backs = append(backs, c)
		}
		// A back stored while the question was written sorts before it, and is judged as a later one.
		if q := written.of[c.ID]; q != nil {
			ask, asked = q, before
		}
	}
	if len(backs) < MaxBacksADay || ask != nil && limitSettled(comments, questions, ask) {
		return nil, nil
	}
	return backs, ask
}

// QuestionID is the id of the question asked about a comment; QuestionID of it is the next
// one, after that was deleted. It keeps the time part, as an id of the database has one.
func QuestionID(about bson.ObjectID) bson.ObjectID {
	sum := sha256.Sum256(append([]byte("question about "), about[:]...))
	id := about
	copy(id[4:], sum[:])
	return id
}

// askedAgain is how many deleted questions of one back are looked through.
const askedAgain = 5

// limitQuestions are the questions of the limit by the back each was written about.
type limitQuestions struct {
	of    map[bson.ObjectID]*Comment // by the id of the back
	bound map[bson.ObjectID]bool     // by the id of the question
}

func isLimitQuestion(c *Comment) bool {
	return c.Type == CommentDecision && c.AuthorID == ReviewLimitAuthor && c.DeletedAt == nil && c.MergedFrom == ""
}

func questionsByBack(comments []*Comment) limitQuestions {
	out := limitQuestions{of: map[bson.ObjectID]*Comment{}, bound: map[bson.ObjectID]bool{}}
	asked := map[bson.ObjectID]*Comment{}
	for _, c := range comments {
		if isLimitQuestion(c) {
			asked[c.ID] = c
		}
	}
	for _, c := range comments {
		if c.Review == nil || c.Review.Verdict != ReviewBack {
			continue
		}
		for id, n := QuestionID(c.ID), 0; n < askedAgain; id, n = QuestionID(id), n+1 {
			if q := asked[id]; q != nil {
				out.of[c.ID], out.bound[id] = q, true
			}
		}
	}
	return out
}

// asksAbout reports whether the question that followed the backs asked answers for the back
// next too. It is about the work of the newest of them: one more reviewer of that work, who
// found no first blocker there.
func asksAbout(asked []*Review, next *Review) bool {
	if len(asked) == 0 || !sameCommit(asked[len(asked)-1].roundID(), next.roundID()) {
		return false
	}
	blocks := func(p ReviewPoint) bool { return p.Severity == SeverityBlocker }
	knew := slices.ContainsFunc(asked, func(r *Review) bool {
		return sameCommit(r.roundID(), next.roundID()) && slices.ContainsFunc(r.Points, blocks)
	})
	return knew || !slices.ContainsFunc(next.Points, blocks)
}

// limitSettled reports whether ask itself was decided: a question of the task that has
// it among its positions is answered, by the owner or with what two models agreed on, or
// a person decided in a comment that names it. A decision in other words is about ask
// when a comment of it names the id of ask. An answer that only came later says
// nothing: it can be about anything, also an "Agree" that nobody recorded yet.
func limitSettled(comments []*Comment, questions []Question, ask *Comment) bool {
	about := map[string]bool{ask.ID.Hex(): true}
	for _, c := range comments {
		if c.Type != CommentDecision || c.DeletedAt != nil || c.MergedFrom != "" || !strings.Contains(c.Body, ask.ID.Hex()) {
			continue
		}
		if c.AuthorType == string(actor.TypeUser) {
			return true
		}
		about[c.ID.Hex()] = true
	}
	return slices.ContainsFunc(questions, func(q Question) bool {
		return q.AnsweredAt != nil && q.Answer != "" && q.AnsweredWith != AnswerMoot &&
			slices.ContainsFunc(q.Positions, func(p Position) bool { return about[p.CommentID] })
	})
}
