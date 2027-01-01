package model

import (
	"strings"
	"time"
)

// A Question is something an agent (or the owner) needs the owner to decide
// before the work can go on. It is data on the task, not a comment, so open
// questions can be listed, counted and answered in a form: the asker gives
// a recommended answer and why, and the owner either accepts it in one
// click or writes their own answer (the "grill me" pattern). Every text is
// untrusted (agents write them): templ escapes it.
type Question struct {
	// ID is "Q1", "Q2"… unique within the task and never reused.
	ID          string    `bson:"id"                    json:"id"`
	Text        string    `bson:"text"                  json:"text"`
	Why         string    `bson:"why,omitempty"         json:"why,omitempty"`
	Recommended string    `bson:"recommended,omitempty" json:"recommended,omitempty"`
	Tried       string    `bson:"tried,omitempty"       json:"tried,omitempty"` // what the asker checked before asking
	AskedBy     string    `bson:"askedBy"               json:"askedBy"`
	AskedAt     time.Time `bson:"askedAt"            json:"askedAt"`
	// SessionID is the Claude Code session that asked (ask_owner session_id),
	// so the owner's answer goes back to it. Empty when the asker did not
	// say; never shown to the owner.
	SessionID string `bson:"sessionID,omitempty" json:"sessionID,omitempty"`
	// OwnerID is the person whose agent asked, set only in a shared tenant: the
	// triage answers without a request and must find that person's session.
	OwnerID string `bson:"ownerID,omitempty" json:"-"`
	// Ref ties the question to something code created it for (a tier split
	// proposal, no longer asked; see SplitRefPrefix). Only code sets it; no
	// tool or form accepts it.
	Ref string `bson:"ref,omitempty" json:"-"`
	// Gap is the key of the finding of an epic QA round that the question is about. The
	// owner's answer is a decision like any other, and lets a later round close the gap.
	// Only code sets it.
	Gap string `bson:"gap,omitempty" json:"-"`
	// Commits are the full ids of the commits that the recommended answer
	// approves for release: accepting it sets the approvals.
	Commits []string `bson:"commits,omitempty" json:"commits,omitempty"`
	// Publish is the version of a library that the recommended answer publishes.
	Publish *Publish `bson:"publish,omitempty" json:"publish,omitempty"`
	// MergePR is the pull request that the question asks somebody to merge. Its merge
	// ends the question, whoever made it.
	MergePR *PullRef `bson:"mergePR,omitempty" json:"mergePR,omitempty"`
	// Positions are what two models said about it before it was asked, or before
	// they settled it themselves (AnswerAgreed).
	Positions []Position `bson:"positions,omitempty" json:"positions,omitempty"`
	// OwnerHands is what the work needs from somebody with the say: a secret, an
	// account, a permission. Kind says who gives it (OwnerKinds, AgreedKinds); empty
	// on a question from before there were kinds, and on one with Commits or Publish.
	OwnerHands string `bson:"ownerHands,omitempty" json:"ownerHands,omitempty"`
	Kind       string `bson:"kind,omitempty"       json:"kind,omitempty"`
	// Replaces is the older question whose decision the answer to this one takes the
	// place of: a recorded answer is never edited.
	Replaces string `bson:"replaces,omitempty" json:"replaces,omitempty"`
	// AsksAgain is the question that agents closed as no longer needed and that the owner
	// asked for again with this one (Task.AskAgain).
	AsksAgain string `bson:"asksAgain,omitempty" json:"asksAgain,omitempty"`
	// Answer is empty while the question is open.
	Answer string `bson:"answer,omitempty" json:"answer,omitempty"`
	// AnsweredWith is AnswerRecommended (the owner accepted the
	// recommendation) or AnswerOwn (the owner wrote it).
	AnsweredWith string     `bson:"answeredWith,omitempty" json:"answeredWith,omitempty"`
	AnsweredAt   *time.Time `bson:"answeredAt,omitempty"   json:"answeredAt,omitempty"`
	// RecordedBy is who answered the question for the owner: the agent that settled or
	// closed an open one (SettledAnswer), or ByOrchestrator. Empty: the owner answered it, or
	// the asker gave the answer with it.
	RecordedBy string `bson:"recordedBy,omitempty" json:"recordedBy,omitempty"`
	// Triage is set when the question was sorted before it reached the owner
	// (see QuestionTriage). Nil: it went straight to the owner.
	Triage *QuestionTriage `bson:"triage,omitempty" json:"triage,omitempty"`
}

// How a question was answered.
const (
	AnswerRecommended = "recommended"
	AnswerOwn         = "own"
	// AnswerChat: the owner answered in a conversation with an agent (a
	// grilling in the terminal) and the agent recorded question and answer
	// together, so the decision lives on the task and not only in a chat.
	AnswerChat = "chat"
	// AnswerAgreed: two models agreed (see Question.Positions) and an agent
	// recorded what they decided. The owner was not asked.
	AnswerAgreed = "agreed"
	// AnswerMoot: nobody answered; the question was closed because it no longer applies.
	// The system does that (its task was cancelled, its pull request merged), or two
	// models (ClosedBy). It is not a decision of the owner.
	AnswerMoot = "moot"
)

// ByOrchestrator is the RecordedBy of an answer that iamhero took from the
// recommendation, because two models agreed when the question was asked.
const ByOrchestrator = "the orchestrator"

// WasOpen reports whether an answered question waited for its answer first.
func (q *Question) WasOpen() bool { return q.AnsweredAt != nil && q.AnsweredAt.After(q.AskedAt) }

// SplitRefPrefix starts the Ref of a tier split proposal; the rest is the
// prediction run's generation.
const SplitRefPrefix = "tiersplit:"

// IsSplitProposal reports whether the question is the system's offer to split
// the task into subtasks. It does not hold the task back from done: if the
// task gets subtasks or is closed the offer is moot.
func (q *Question) IsSplitProposal() bool { return strings.HasPrefix(q.Ref, SplitRefPrefix) }

// Question limits: a task is not a questionnaire, and a long text belongs
// in the description.
const (
	MaxQuestions           = 30
	MaxQuestionsPerAsk     = 10
	MaxQuestionChars       = 1000
	MaxQuestionWhyChars    = 1000
	MaxQuestionCommits     = 20
	MaxQuestionTriedChars  = 300 // read on a phone, above the ACCEPT button
	MaxRecommendedChars    = 2000
	MaxQuestionAnswerChars = 4000
	// MaxSessionIDChars is the same bound reply_to_owner puts on a session
	// id (Claude Code uses UUIDs).
	MaxSessionIDChars = 200
)

// Open reports whether the question still needs a decision: it waits for the
// owner, or it is being sorted and may still reach them. A question returned
// to its asker is not open.
func (q *Question) Open() bool { return q.AnsweredAt == nil && !q.Returned() }

// OpenQuestions counts the task's questions that wait for the owner.
func (t *Task) OpenQuestions() int {
	n := 0
	for i := range t.Questions {
		if t.Questions[i].WaitsForOwner() {
			n++
		}
	}
	return n
}

// BlockingQuestions are the open questions that hold the task back from done:
// the owner's own, not the system's split offer (that one is moot once the
// task is closed or has subtasks). One that is still being sorted counts: it
// may turn out to be the owner's.
func (t *Task) BlockingQuestions() []Question {
	var out []Question
	for i := range t.Questions {
		if q := &t.Questions[i]; q.Open() && !q.IsSplitProposal() {
			out = append(out, *q)
		}
	}
	return out
}

// CleanQuestionText trims a question field; empty stays empty.
func CleanQuestionText(s string) string { return strings.TrimSpace(s) }

// Question finds a question of the task by its id, nil when there is none.
func (t *Task) Question(id string) *Question {
	for i := range t.Questions {
		if t.Questions[i].ID == id {
			return &t.Questions[i]
		}
	}
	return nil
}
